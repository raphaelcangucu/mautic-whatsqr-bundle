package session

import (
	"context"
	"errors"
	"go.mau.fi/whatsmeow/types"
	"testing"
)

const modernBR = "5531987654321"
const historicBR = "553187654321"

func mobileAnswer(number, lid, phone string) types.IsOnWhatsAppResponse {
	return types.IsOnWhatsAppResponse{Query: "+" + number, IsIn: true, JID: types.NewJID(lid, types.HiddenUserServer), PhoneNumber: types.NewJID(phone, types.DefaultUserServer)}
}

func TestCheckNumbersRequiresTwoIndependentMatches(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name   string
		second []types.IsOnWhatsAppResponse
		ok     bool
	}{
		{"same account", []types.IsOnWhatsAppResponse{mobileAnswer(historicBR, "11", historicBR)}, true},
		{"different account", []types.IsOnWhatsAppResponse{mobileAnswer(historicBR, "12", historicBR)}, false},
		{"wrong echo", []types.IsOnWhatsAppResponse{mobileAnswer(modernBR, "11", historicBR)}, false},
		{"different public phone", []types.IsOnWhatsAppResponse{mobileAnswer(historicBR, "11", modernBR)}, false},
		{"negative", []types.IsOnWhatsAppResponse{{Query: historicBR}}, false},
		{"missing", nil, false},
		{"ambiguous", []types.IsOnWhatsAppResponse{mobileAnswer(historicBR, "11", historicBR), mobileAnswer(historicBR, "12", historicBR)}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			lookup := func(_ context.Context, n []string) ([]types.IsOnWhatsAppResponse, error) {
				calls++
				if len(n) != 1 {
					t.Fatal(n)
				}
				if calls == 1 && n[0] == "+"+modernBR {
					return []types.IsOnWhatsAppResponse{mobileAnswer(modernBR, "11", historicBR)}, nil
				}
				if calls != 2 || n[0] != "+"+historicBR {
					t.Fatal(n)
				}
				return tt.second, nil
			}
			checks, err := checkNumbers(ctx, "device", []string{modernBR}, lookup)
			if err != nil || calls != 2 {
				t.Fatal(err, calls)
			}
			r := checks[0]
			if tt.ok {
				if r.Status != "same_account" || len(r.Account) != 64 || r.destination != types.NewJID("11", types.HiddenUserServer) {
					t.Fatal(r)
				}
				for _, test := range []struct {
					device, expected string
					ok               bool
				}{{"device", r.Account, true}, {"device", "changed", false}, {"different", r.Account, false}} {
					calls = 0
					id, err := verifiedDestination(ctx, test.device, modernBR, test.expected, lookup)
					if test.ok && (err != nil || id != r.destination) || !test.ok && (!errors.Is(err, ErrRecipientMismatch) || !id.IsEmpty()) {
						t.Fatal(id, err)
					}
				}
			} else if r.Status != "mismatch" || r.Account != "" || !r.destination.IsEmpty() {
				t.Fatal(r)
			}
		})
	}
}
func TestNoChallengeForNegativeAmbiguousFixedOrUnrelated(t *testing.T) {
	const fixed = "5531934567890"
	const foreign = "14155550100"
	calls := 0
	lookup := func(_ context.Context, n []string) ([]types.IsOnWhatsAppResponse, error) {
		calls++
		if len(n) != 5 {
			t.Fatal(n)
		}
		return []types.IsOnWhatsAppResponse{mobileAnswer(foreign, "22", foreign), mobileAnswer(fixed, "33", "553134567890"), {Query: modernBR}, mobileAnswer("5511987654321", "44", historicBR), mobileAnswer("5521987654321", "55", "552187654321"), {Query: "5521987654321"}}, nil
	}
	c, err := checkNumbers(context.Background(), "device", []string{modernBR, foreign, fixed, "5511987654321", "5521987654321"}, lookup)
	if err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	for i, s := range []string{"unconfirmed", "exact", "mismatch", "mismatch", "mismatch"} {
		if c[i].Status != s {
			t.Fatal(c)
		}
	}
}
func TestFailedChallengeIsNotNegative(t *testing.T) {
	offline := errors.New("offline")
	calls := 0
	lookup := func(_ context.Context, n []string) ([]types.IsOnWhatsAppResponse, error) {
		calls++
		if calls == 1 {
			return []types.IsOnWhatsAppResponse{mobileAnswer(modernBR, "11", historicBR)}, nil
		}
		return nil, offline
	}
	r, err := checkNumbers(context.Background(), "device", []string{modernBR}, lookup)
	if !errors.Is(err, offline) || r != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}
