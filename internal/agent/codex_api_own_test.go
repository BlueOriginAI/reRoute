package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// On reroute API, one of Codex's own models picked as its default keeps
// reroute as Codex's provider, reroute's models in its picker: the model goes
// as reroute serves it on the ChatGPT account. Picking it used to take reroute
// out, and every model of reroute's left Codex's picker with it (#701). Back
// on ChatGPT, the model is Codex's own again, straight to OpenAI.
func TestCodexAPIKeepsRerouteOnOwnModel(t *testing.T) {
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, "model = \"gpt-a\"\n")
	dir := filepath.Join(home, ".codex")
	os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":[
		{"slug":"gpt-a","display_name":"A","priority":1},
		{"slug":"gpt-b","display_name":"B","priority":2}]}`), 0o644)
	catalogPath := filepath.Join(dir, "reroute-models.json")
	wired := func(model string) {
		t.Helper()
		cfg := read()
		if !strings.Contains(cfg, `model_provider = "reroute"`) || !strings.Contains(cfg, "model_catalog_json") ||
			!strings.Contains(cfg, "openai_base_url") || !strings.Contains(cfg, `model = "`+model+`"`) {
			t.Fatalf("not wired on %s:\n%s", model, cfg)
		}
		b, err := os.ReadFile(catalogPath)
		if err != nil || !strings.Contains(string(b), `"fake/m1"`) {
			t.Fatalf("reroute's models not in Codex's catalog (%v):\n%s", err, b)
		}
	}
	cx := codex(home)
	login, model := cx.Field("login"), cx.Fields[0]

	// reroute API chosen on Codex's own model wires reroute in at once
	if err := login.Set("api"); err != nil {
		t.Fatal(err)
	}
	wired("codex/gpt-a")

	// a reroute model, then Codex's own again: reroute stays
	if err := model.Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	wired("fake/m1")
	if err := model.Set("gpt-b"); err != nil {
		t.Fatal(err)
	}
	wired("codex/gpt-b")

	// the picker offers Codex's own as they are set, under their names
	found := false
	for _, o := range model.Options(nil) {
		if o.Group == "OpenAI" && o.Value == "codex/gpt-b" && o.Label == "gpt-b" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Codex's own models in the picker: %+v", model.Options(nil))
	}
	if got := model.Get(); got != "codex/gpt-b" {
		t.Fatalf("model = %q", got)
	}

	// one reroute doesn't serve is refused, the config left as it was
	before := read()
	if err := model.Set("gpt-zzz"); err == nil {
		t.Fatal("a model reroute doesn't serve was taken on reroute API")
	}
	if read() != before {
		t.Fatalf("a refused model changed the config:\n%s", read())
	}

	// back on ChatGPT: Codex's own model, straight to OpenAI
	if err := login.Set(""); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if !strings.Contains(cfg, `model = "gpt-b"`) || strings.Contains(cfg, "model_provider =") ||
		strings.Contains(cfg, "openai_base_url") || strings.Contains(cfg, "model_catalog_json") {
		t.Fatalf("back on ChatGPT:\n%s", cfg)
	}
	if err := model.Set("gpt-a"); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); !strings.Contains(cfg, `model = "gpt-a"`) || strings.Contains(cfg, "openai_base_url") {
		t.Fatalf("own model on ChatGPT:\n%s", cfg)
	}
}

// A Codex an older reroute left on its own model, unwired, while its sign-in
// is reroute API (#701's config) is wired again at the next sync.
func TestCodexAPISyncWiresOwnModel(t *testing.T) {
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, "model = \"gpt-a\"\n")
	dir := filepath.Join(home, ".codex")
	os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":[{"slug":"gpt-a","display_name":"A","priority":1}]}`), 0o644)
	cx := codex(home)
	// the choice alone, as the old code kept it on Codex's own model
	stash(map[string]string{here(home).key("codex.login"): "api"})
	if err := cx.Sync(); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); !strings.Contains(cfg, `model_provider = "reroute"`) || !strings.Contains(cfg, `model = "codex/gpt-a"`) {
		t.Fatalf("after sync:\n%s", cfg)
	}
}
