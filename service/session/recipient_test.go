package session

import (
	"context"
	"errors"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func TestResolvePhoneNeverLooksUpAnotherNumber(t *testing.T) {
	// A positive lookup for the shorter number is not proof that the two
	// accounts are the same, even for a plausible legacy mobile spelling.
	for _, number := range []string{"5519930001234", "5531970001234", "5511999990000"} {
		t.Run(number, func(t *testing.T) {
			calls := 0
			jid, err := resolvePhone(context.Background(), number, func(_ context.Context, p []string) ([]types.IsOnWhatsAppResponse, error) {
				calls++
				if len(p) != 1 || p[0] != "+"+number {
					t.Fatalf("unexpected lookup %v", p)
				}
				return []types.IsOnWhatsAppResponse{{Query: p[0], IsIn: false}}, nil
			})
			if !errors.Is(err, ErrRecipientUnconfirmed) || !jid.IsEmpty() || calls != 1 {
				t.Fatal(jid, err, calls)
			}
		})
	}
}

func TestResolvePhoneChecksReturnedAccount(t *testing.T) {
	const mobile = "5519930001234"
	const landline = "551930001234"
	const oldMobile = "551199990000"
	const newMobile = "5511999990000"
	pn := func(n string) types.JID { return types.NewJID(n, types.DefaultUserServer) }
	lid := types.NewJID("123456", types.HiddenUserServer)
	for _, tc := range []struct {
		name, number string
		jid, phone   types.JID
		ok           bool
	}{
		{"mobile", mobile, pn(mobile), types.EmptyJID, true},
		{"confirmed private ID", mobile, lid, pn(mobile), true},
		{"landline explicitly requested", landline, pn(landline), types.EmptyJID, true},
		{"mobile to landline", mobile, pn(landline), types.EmptyJID, false},
		{"private ID linked to landline", mobile, lid, pn(landline), false},
		{"private ID without phone", mobile, lid, types.EmptyJID, false},
		{"conflicting returned phone", mobile, pn(mobile), pn(landline), false},
		{"conflicting address", mobile, pn(landline), pn(mobile), false},
		{"mobile alias on original lookup", newMobile, pn(oldMobile), types.EmptyJID, false},
		{"private ID with mobile alias", newMobile, lid, pn(oldMobile), false},
		{"private ID without mobile confirmation", newMobile, lid, types.EmptyJID, false},
		{"mobile with explicit nine", newMobile, lid, pn(newMobile), true},
		{"different area code", newMobile, pn("552199990000"), types.EmptyJID, false},
		{"unsupported server", mobile, types.NewJID(mobile, types.GroupServer), pn(mobile), false},
		{"international", "14155550100", pn("14155550100"), types.EmptyJID, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jid, err := resolvePhone(context.Background(), tc.number, func(_ context.Context, p []string) ([]types.IsOnWhatsAppResponse, error) {
				if len(p) != 1 || p[0] != "+"+tc.number {
					t.Fatalf("unexpected lookup %v", p)
				}
				return []types.IsOnWhatsAppResponse{{Query: tc.number, IsIn: true, JID: tc.jid, PhoneNumber: tc.phone}}, nil
			})
			if tc.ok {
				if err != nil || jid != tc.jid.ToNonAD() {
					t.Fatal(jid, err)
				}
			} else if !errors.Is(err, ErrRecipientMismatch) || !jid.IsEmpty() {
				t.Fatal("unsafe recipient", jid, err)
			}
		})
	}
}

func TestResolvePhoneNeverGuessesOrUsesAnotherQuery(t *testing.T) {
	jid, err := resolvePhone(context.Background(), "5511987654321", func(_ context.Context, p []string) ([]types.IsOnWhatsAppResponse, error) {
		return []types.IsOnWhatsAppResponse{{Query: "+wrong", IsIn: true, JID: types.NewJID("wrong", types.DefaultUserServer)}}, nil
	})
	if !errors.Is(err, ErrRecipientMismatch) || !jid.IsEmpty() {
		t.Fatal("unsafe recipient")
	}
}

func TestResolvePhoneDoesNotRetryATransportFailure(t *testing.T) {
	calls := 0
	_, err := resolvePhone(context.Background(), "5511999990000", func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error) {
		calls++
		return nil, errors.New("offline")
	})
	if err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestResolvePhoneRejectsAmbiguousAccounts(t *testing.T) {
	const number = "5519999991234"
	phone := types.NewJID(number, types.DefaultUserServer)
	jid, err := resolvePhone(context.Background(), number, func(_ context.Context, _ []string) ([]types.IsOnWhatsAppResponse, error) {
		return []types.IsOnWhatsAppResponse{
			{Query: "+" + number, IsIn: true, JID: types.NewJID("1234", types.HiddenUserServer), PhoneNumber: phone},
			{Query: "+" + number, IsIn: true, JID: types.NewJID("5678", types.HiddenUserServer), PhoneNumber: phone},
		}, nil
	})
	if !errors.Is(err, ErrRecipientMismatch) || !jid.IsEmpty() {
		t.Fatal(jid, err)
	}
}

func TestResolvePhoneMissingOrContradictoryEvidenceIsNotANegativeLookup(t *testing.T) {
	const number = "5519999991234"
	yes := types.IsOnWhatsAppResponse{Query: number, IsIn: true, JID: types.NewJID(number, types.DefaultUserServer)}
	no := types.IsOnWhatsAppResponse{Query: number, IsIn: false}
	for _, results := range [][]types.IsOnWhatsAppResponse{nil, {yes, no}, {no, yes}} {
		jid, err := resolvePhone(context.Background(), number, func(context.Context, []string) ([]types.IsOnWhatsAppResponse, error) { return results, nil })
		if !errors.Is(err, ErrRecipientMismatch) || !jid.IsEmpty() {
			t.Fatal(jid, err)
		}
	}
}
