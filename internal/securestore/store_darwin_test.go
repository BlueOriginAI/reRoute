//go:build darwin && cgo

package securestore

import (
	"os"
	"strings"
	"testing"
)

func TestProductionAccountStorageNeverUsesKeychain(t *testing.T) {
	for _, path := range []string{"../remocodeaccount/account.go", "../entitlement/entitlement.go"} {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(source), "securestore.System{") {
			t.Fatalf("%s still stores account data in the Keychain", path)
		}
		if !strings.Contains(string(source), "securestore.File{") {
			t.Fatalf("%s must explicitly use private account files", path)
		}
	}
}
