package session

import (
	"context"
	"errors"
	"strings"

	"go.mau.fi/whatsmeow/types"
)

var (
	ErrRecipientMismatch    = errors.New("session: telefone da conta WhatsApp divergente ou ausente")
	ErrRecipientUnconfirmed = errors.New("session: numero de destino nao confirmado no WhatsApp")
)

// Query only the requested number. A separate lookup with a digit removed
// could find a different account, including a Brazilian landline.
func resolvePhone(ctx context.Context, number string, lookup func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error)) (types.JID, error) {
	results, err := lookup(ctx, []string{"+" + number})
	if err != nil {
		return types.EmptyJID, err
	}
	var dest types.JID
	negative := false
	for _, result := range results {
		if strings.TrimPrefix(result.Query, "+") != number {
			continue
		}
		if !result.IsIn {
			negative = true
			continue
		}
		jid := result.JID.ToNonAD()
		if !confirmedPhone(number, jid, result.PhoneNumber) || (!dest.IsEmpty() && jid != dest) {
			return types.EmptyJID, ErrRecipientMismatch
		}
		dest = jid
	}
	// Only an explicit negative lookup may mark a contact as unreachable.
	if negative && dest.IsEmpty() {
		return types.EmptyJID, ErrRecipientUnconfirmed
	}
	if negative || dest.IsEmpty() {
		return types.EmptyJID, ErrRecipientMismatch
	}
	return dest, nil
}

// An opaque LID alone does not prove the destination. If WhatsApp includes
// both a public JID and a phone, neither may contradict the original number.
func confirmedPhone(number string, jid, phone types.JID) bool {
	if number == "" || jid.User == "" {
		return false
	}
	expected := types.NewJID(number, types.DefaultUserServer)
	if !phone.IsEmpty() && phone.ToNonAD() != expected {
		return false
	}
	if jid.Server == types.HiddenUserServer {
		return !phone.IsEmpty()
	}
	return jid == expected
}
