package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"go.mau.fi/whatsmeow/types"
)

// Never expose a raw WhatsApp account ID. The reference is bound to the requested
// number and the sending device, and is never sufficient to authorize a send.
type RecipientCheck struct {
	Number      string `json:"number"`
	Status      string `json:"status"`
	Account     string `json:"account,omitempty"`
	destination types.JID
}

type phoneLookup func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error)

var mobileBR = regexp.MustCompile(`^55[1-9][1-9]9[6-9][0-9]{7}$`)
var international = regexp.MustCompile(`^[1-9][0-9]{7,14}$`)

func validNumbers(numbers []string) bool {
	if len(numbers) == 0 || len(numbers) > 50 {
		return false
	}
	seen := make(map[string]bool, len(numbers))
	for _, n := range numbers {
		if !international.MatchString(n) || seen[n] {
			return false
		}
		seen[n] = true
	}
	return true
}

var ErrInvalidNumbers = errors.New("invalid phone batch")

// Group by echoed query, never by position. Multiple answers for a query are
// ambiguous, even when one of the answers looks valid.
func answers(ctx context.Context, numbers []string, lookup phoneLookup) (map[string]types.IsOnWhatsAppResponse, error) {
	requests := make([]string, len(numbers))
	for i, n := range numbers {
		requests[i] = "+" + n
	}
	rows, err := lookup(ctx, requests)
	if err != nil {
		return nil, err
	}
	result := make(map[string]types.IsOnWhatsAppResponse, len(rows))
	for _, r := range rows {
		n := strings.TrimPrefix(r.Query, "+")
		if _, exists := result[n]; exists {
			result[n] = types.IsOnWhatsAppResponse{}
			continue
		}
		result[n] = r
	}
	return result, nil
}

func checkNumbers(ctx context.Context, device string, numbers []string, lookup phoneLookup) ([]RecipientCheck, error) {
	if !validNumbers(numbers) {
		return nil, ErrInvalidNumbers
	}
	first, err := answers(ctx, numbers, lookup)
	if err != nil {
		return nil, err
	}
	checks := make([]RecipientCheck, len(numbers))
	var proofNumbers []string
	candidates := map[int]string{}
	for i, n := range numbers {
		r := first[n]
		c := RecipientCheck{Number: n, Status: "mismatch"}
		jid := r.JID.ToNonAD()
		pn := r.PhoneNumber.ToNonAD()
		switch {
		case r.Query == "":
		case !r.IsIn:
			c.Status = "unconfirmed"
		case confirmedPhone(n, jid, pn):
			c.Status = "exact"
			c.destination = jid
		case mobileBR.MatchString(n) && jid.Server == types.HiddenUserServer && jid.User != "" &&
			pn == types.NewJID(n[:4]+n[5:], types.DefaultUserServer):
			// Only challenge an explicit public number returned WITH the private
			// account of the original positive answer. Never try guessing a number.
			candidates[i] = pn.User
			proofNumbers = append(proofNumbers, pn.User)
		}
		checks[i] = c
	}
	if len(proofNumbers) > 0 {
		proof, err := answers(ctx, proofNumbers, lookup)
		if err != nil {
			return nil, err
		}
		for i, n := range candidates {
			r := proof[n]
			orig := first[numbers[i]].JID.ToNonAD()
			if r.IsIn && r.JID.ToNonAD() == orig && r.PhoneNumber.ToNonAD() == types.NewJID(n, types.DefaultUserServer) {
				checks[i].Status = "same_account"
				checks[i].destination = orig
			}
		}
	}
	for i, c := range checks {
		if !c.destination.IsEmpty() {
			digest := sha256.Sum256([]byte(device + "\x00" + c.Number + "\x00" + c.destination.String()))
			checks[i].Account = hex.EncodeToString(digest[:])
		}
	}
	return checks, nil
}

func (c *whatsmeowClient) CheckRecipients(ctx context.Context, numbers []string) ([]RecipientCheck, error) {
	return checkNumbers(ctx, c.JID(), numbers, c.cli.IsOnWhatsApp)
}

func (m *Manager) CheckRecipients(ctx context.Context, id string, numbers []string) ([]RecipientCheck, error) {
	if !validNumbers(numbers) {
		return nil, ErrInvalidNumbers
	}
	client, err := m.connectedClient(id)
	if err != nil {
		return nil, err
	}
	checker, ok := client.(interface {
		CheckRecipients(context.Context, []string) ([]RecipientCheck, error)
	})
	if !ok {
		return nil, ErrNotConnected
	}
	return checker.CheckRecipients(ctx, numbers)
}

// Resolve again at dispatch. A missing result, a changed binding or a different
// device must never route a job to an account other than the validated one.
func verifiedDestination(ctx context.Context, device, number, account string, lookup phoneLookup) (types.JID, error) {
	checks, err := checkNumbers(ctx, device, []string{number}, lookup)
	if err != nil {
		return types.EmptyJID, err
	}
	c := checks[0]
	if c.Status == "unconfirmed" {
		return types.EmptyJID, ErrRecipientUnconfirmed
	}
	if c.destination.IsEmpty() || (account != "" && c.Account != account) {
		return types.EmptyJID, ErrRecipientMismatch
	}
	return c.destination, nil
}

func (m *Manager) SendChecked(ctx context.Context, id, to, text, account string) (string, error) {
	if !international.MatchString(to) || len(account) != 64 {
		return "", ErrRecipientMismatch
	}
	client, err := m.connectedClient(id)
	if err != nil {
		return "", err
	}
	checked, ok := client.(interface {
		SendCheckedText(context.Context, string, string, string) (string, error)
	})
	if !ok {
		return "", ErrRecipientMismatch
	}
	return checked.SendCheckedText(ctx, to, text, account)
}
