package rpc

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/seal/pass"
	ward "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc/metadata"
)

// shop is the only app that bell serves, without a key.
type shop struct{}

func (shop) Serves(app string) bool          { return app == "shop" }
func (shop) Key(string) (string, bool, bool) { return "", false, false }

// A user behind a gateway is the one whose identity it signed, unchanged
// since; the header that names a backend's user does not name them.
func TestGatewayIdentity(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	verifier := func(secrets ...string) *ward.Verifier {
		v, err := ward.NewVerifier(ward.VerifierConfig{Issuer: "https://ward.test", Apps: []string{"shop"}, JWKSURL: "http://127.0.0.1:1/jwks", GatewaySecrets: secrets})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	signer, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	md := metadata.MD{}
	if err := signer.Write(ward.MetadataCarrier(md), pass.Identity{Subject: "alice", App: "shop", AuthMethod: "jwt", Scopes: []string{"inbox"}}); err != nil {
		t.Fatal(err)
	}
	for k := range md {
		if !slices.ContainsFunc(ForwardHeaders, func(h string) bool { return strings.EqualFold(h, k) }) {
			t.Errorf("%s is not forwarded", k)
		}
	}
	md.Set(UserHeader, "bob")

	auth := &Auth{Apps: shop{}, Verifier: verifier(base64.StdEncoding.EncodeToString(secret))}
	ctx, err := auth.Authenticate(metadata.NewIncomingContext(t.Context(), md), "")
	if err != nil {
		t.Fatal(err)
	}
	if u, err := auth.User(ctx); err != nil || u.App != "shop" || u.ID != "alice" {
		t.Errorf("user %+v, %v", u, err)
	}
	if err := auth.Authorize(ctx, "inbox"); err != nil {
		t.Error(err)
	}
	if err := auth.Authorize(ctx, "other"); err == nil {
		t.Error("a scope that was not signed is allowed")
	}

	// Without gateway secrets, the headers mean nothing.
	if _, err := (&Auth{Apps: shop{}, Verifier: verifier()}).Authenticate(metadata.NewIncomingContext(t.Context(), md), ""); err == nil {
		t.Error("an identity was read without a gateway secret")
	}
	forged := md.Copy()
	forged.Set(pass.HeaderSubject, "mallory")
	twice := md.Copy()
	twice.Append(pass.HeaderSubject, "mallory")
	for name, md := range map[string]metadata.MD{"changed": forged, "repeated": twice} {
		if _, err := auth.Authenticate(metadata.NewIncomingContext(t.Context(), md), ""); err == nil {
			t.Errorf("%s subject: want an error", name)
		}
	}
}
