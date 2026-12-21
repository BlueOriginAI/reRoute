package gallery

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"strings"
)

// Save archives generated image bytes once, including when multiple image
// entry points handle the same result. Existing prompt metadata is retained.
func (s Store) Save(data []byte, prompt, model string) (Image, error) {
	if len(data) == 0 || len(data) > maxImage {
		return Image{}, errors.New("image exceeds size limit")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 32768 || cfg.Height > 32768 {
		return Image{}, errors.New("invalid image content")
	}
	if format != "png" && format != "jpeg" && format != "webp" {
		return Image{}, errors.New("unsupported image content")
	}
	if err = os.MkdirAll(s.Dir, 0700); err != nil {
		return Image{}, err
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return Image{}, err
	}
	defer root.Close()
	hash := sha256.Sum256(data)
	base := hex.EncodeToString(hash[:])
	name := base + "." + format
	if err = archiveFile(root, name, data); err != nil {
		return Image{}, err
	}
	info, err := regular(root, name, maxImage)
	if err != nil {
		return Image{}, err
	}
	im := Image{Name: name, Bytes: info.Size(), ModifiedAt: info.ModTime().UnixMilli()}
	meta, err := json.Marshal(map[string]string{"prompt": prompt, "model": model})
	if len(meta) > 256<<10 {
		return im, errors.New("image metadata exceeds size limit")
	}
	if err == nil {
		err = archiveFile(root, base+".json", meta)
	}
	return im, err
}

func archiveFile(root *os.Root, name string, data []byte) error {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	tmp := ".pending-" + hex.EncodeToString(nonce)
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	err = root.Link(tmp, name)
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	// A concurrent writer may have committed this content first. Metadata's
	// first writer wins, but image bytes must match their content-addressed name.
	if strings.HasSuffix(name, ".json") {
		_, err = regular(root, name, 256<<10)
		return err
	}
	if _, err = regular(root, name, maxImage); err != nil {
		return err
	}
	existing, err := root.Open(name)
	if err != nil {
		return err
	}
	defer existing.Close()
	got, err := io.ReadAll(io.LimitReader(existing, maxImage+1))
	if err != nil {
		return err
	}
	if !bytes.Equal(got, data) {
		return fmt.Errorf("archive filename collision: %s", name)
	}
	return nil
}
