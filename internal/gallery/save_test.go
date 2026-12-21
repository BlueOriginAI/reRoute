package gallery

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestArchiveGeneratedImage(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 8))); err != nil {
		t.Fatal(err)
	}
	s := Store{t.TempDir()}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.Save(b.Bytes(), "a prompt", "test-model"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	page, err := s.List(0, 20)
	if err != nil || page.Total != 1 {
		t.Fatalf("duplicate or missing images: %+v %v", page, err)
	}
	im := page.Images[0]
	f, _, err := s.Open(im.Name)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	prompt, err := s.Prompt(im.Name)
	if err != nil || prompt == nil || *prompt != "a prompt" {
		t.Fatalf("prompt: %v %v", prompt, err)
	}
	if _, err = s.Save([]byte("invalid"), "", "x"); err == nil {
		t.Fatal("invalid image archived")
	}
	info, err := os.Stat(filepath.Join(s.Dir, im.Name))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
}
func TestDefaultImageDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	got, err := DefaultDirectory()
	if err != nil || got != filepath.Join(home, ".reRoute", "images") {
		t.Fatalf("directory: %q %v", got, err)
	}
}

func TestLegacyGalleryCopiesOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	old := filepath.Join(home, ".remocodebar", "image-mcp")
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	saved(t, old, "old.png")
	if err := os.WriteFile(filepath.Join(old, "old.json"), []byte(`{"prompt":"legacy prompt"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dir, err := DefaultDirectory()
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := (Store{dir}).Prompt("old.png")
	if err != nil || prompt == nil || *prompt != "legacy prompt" {
		t.Fatalf("legacy prompt %v %v", prompt, err)
	}
	if _, err = os.Stat(filepath.Join(old, "old.png")); err != nil {
		t.Fatal("original image removed", err)
	}
	if err = (Store{dir}).Delete("old.png"); err != nil {
		t.Fatal(err)
	}
	if _, err = DefaultDirectory(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "old.png")); !os.IsNotExist(err) {
		t.Fatal("deleted migrated image was copied again")
	}
}
