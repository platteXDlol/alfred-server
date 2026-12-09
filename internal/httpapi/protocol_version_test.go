package httpapi

import (
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/platteXDlol/alfred-server/api"
)

// The health endpoint reports ProtocolVersion, so it must match the pinned contract.
func TestProtocolVersionMatchesPinnedContract(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromData(api.OpenAPI)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Info.Version != ProtocolVersion {
		t.Fatalf("ProtocolVersion = %q, pinned contract is %q", ProtocolVersion, doc.Info.Version)
	}
}
