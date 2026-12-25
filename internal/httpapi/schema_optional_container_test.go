package httpapi

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func TestSchemaNewOptionalContainerHTTPContract(t *testing.T) {
	ctx, s := t.Context(), editorialAITestStore(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	site, host := uuid.New(), uuid.New()
	identity := access.New(s)
	password := uuid.NewString()
	_, err := identity.CreateUser(ctx, site, "schema-opt-admin", password, access.Admin, "", true)
	must(err)
	session, err := identity.SignIn(ctx, site, "schema-opt-admin", password)
	must(err)
	listID, heroID := uuid.New(), uuid.New()
	typeID := uuid.New()
	def := storage.TypeDefinition{
		SiteID: site, TypeID: typeID, Namespace: "contract", Key: "flexhttp", Label: "Flex HTTP",
		Fields: []storage.FieldDefinition{
			{ID: listID, Key: "blocks", Kind: "container", Layout: "flexible", OneLayout: true, Public: true},
			{ID: heroID, ParentID: listID, Key: "hero", Layout: "hero", Kind: "container", Public: true},
		},
	}
	must(s.ProvisionType(ctx, def))
	origin, _ := url.Parse("https://desk.example")
	api, err := New(Config{SiteID: site, HostID: host, Store: s, AdminOrigin: origin, PublicOrigin: origin})
	must(err)
	desk := editorialAIRequest(t, &api, origin)
	endpoint := "/api/v1/types/" + typeID.String()

	// Adding a new optional block with a required field succeeds over HTTP.
	quoteID, wordsID := uuid.New(), uuid.New()
	allowed := def
	allowed.Fields = append(append([]storage.FieldDefinition(nil), def.Fields...),
		storage.FieldDefinition{ID: quoteID, ParentID: listID, Key: "quote", Layout: "quote", Kind: "container", Public: true},
		storage.FieldDefinition{ID: wordsID, ParentID: quoteID, Key: "words", Kind: "text", Required: true, Public: true},
	)
	desk(http.MethodPut, endpoint, session.Token, `"1"`, allowed, http.StatusOK)

	// Adding a required field inside an existing block is still refused with 422.
	refused := allowed
	refused.Fields = append(append([]storage.FieldDefinition(nil), allowed.Fields...),
		storage.FieldDefinition{ID: uuid.New(), ParentID: heroID, Key: "mandatory", Kind: "text", Required: true},
	)
	desk(http.MethodPut, endpoint, session.Token, `"2"`, refused, http.StatusUnprocessableEntity)
}
