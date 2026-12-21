package gallery

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func saved(t *testing.T, dir, name string) {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 4, 8))); err != nil {
		t.Fatal(err)
	}
	f.Close()
}
func TestGalleryCompatibility(t *testing.T) {
	s := Store{t.TempDir()}
	saved(t, s.Dir, "first.png")
	saved(t, s.Dir, "second.png")
	os.WriteFile(filepath.Join(s.Dir, "first.json"), []byte(`{"prompt":"a user prompt"}`), 0600)
	page, err := s.List(0, 1)
	if err != nil || page.Total != 2 || len(page.Images) != 1 || page.Next != 1 {
		t.Fatalf("page: %+v %v", page, err)
	}
	prompt, err := s.Prompt("first.png")
	if err != nil || prompt == nil || *prompt != "a user prompt" {
		t.Fatalf("prompt: %v %v", prompt, err)
	}
	p, err := s.Prompt("second.png")
	if err != nil || p != nil {
		t.Fatal("legacy image should have no prompt")
	}
	f, mime, err := s.Open("first.png")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if mime != "image/png" {
		t.Fatal(mime)
	}
	if err := s.Delete("first.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "first.json")); !os.IsNotExist(err) {
		t.Fatal("metadata retained")
	}
}
func TestGalleryRejectsEscapes(t *testing.T) {
	s := Store{t.TempDir()}
	outside := t.TempDir()
	saved(t, outside, "outside.png")
	if err := os.Symlink(filepath.Join(outside, "outside.png"), filepath.Join(s.Dir, "link.png")); err != nil {
		t.Skip(err)
	}
	for _, name := range []string{"../outside.png", "/tmp/outside.png", "..\\outside.png", "link.png", "file.json"} {
		if f, _, err := s.Open(name); err == nil {
			f.Close()
			t.Errorf("opened %s", name)
		}
		if err := s.Delete(name); err == nil {
			t.Errorf("deleted %s", name)
		}
	}
	p, err := s.List(0, 10)
	if err != nil || p.Total != 0 {
		t.Fatalf("symlink listed: %+v %v", p, err)
	}
	if _, err := os.Stat(filepath.Join(outside, "outside.png")); err != nil {
		t.Fatal("outside file touched")
	}
}
func TestGalleryInvalidData(t *testing.T) {
	s := Store{t.TempDir()}
	os.WriteFile(filepath.Join(s.Dir, "fake.png"), []byte("not an image"), 0600)
	if f, _, err := s.Open("fake.png"); err == nil {
		f.Close()
		t.Fatal("invalid image accepted")
	}
	saved(t, s.Dir, "valid.png")
	os.WriteFile(filepath.Join(s.Dir, "valid.json"), []byte("broken"), 0600)
	if _, err := s.Prompt("valid.png"); err == nil {
		t.Fatal("corrupt metadata treated as absent")
	}
}
