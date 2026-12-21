// Package gallery serves only saved reRoute image results, never arbitrary paths.
package gallery

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "golang.org/x/image/webp"
)

const maxImage = 64 << 20

type Image struct {
	Name       string `json:"name"`
	Bytes      int64  `json:"bytes"`
	ModifiedAt int64  `json:"modifiedAt"`
}
type Page struct {
	Images []Image `json:"images"`
	Total  int     `json:"total"`
	Next   int     `json:"next"`
}
type Store struct{ Dir string }

func DefaultDirectory() (string, error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(h, ".reRoute", "images")
	return dir, copyLegacy(h, dir)
}
func valid(name string) bool {
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".webp":
		return true
	}
	return false
}
func regular(root *os.Root, name string, max int64) (os.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > max {
		return nil, errors.New("file is unavailable or exceeds size limit")
	}
	return info, nil
}
func (s Store) List(offset, limit int) (Page, error) {
	out := Page{Images: []Image{}, Next: -1}
	if offset < 0 || limit < 1 || limit > 200 {
		return out, errors.New("invalid pagination")
	}
	root, err := os.OpenRoot(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return out, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return out, err
	}
	all := []Image{}
	for _, e := range entries {
		if !valid(e.Name()) {
			continue
		}
		info, err := regular(root, e.Name(), maxImage)
		if err != nil {
			continue
		}
		all = append(all, Image{e.Name(), info.Size(), info.ModTime().UnixMilli()})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].ModifiedAt == all[j].ModifiedAt {
			return all[i].Name < all[j].Name
		}
		return all[i].ModifiedAt > all[j].ModifiedAt
	})
	out.Total = len(all)
	if offset >= len(all) {
		return out, nil
	}
	end := min(offset+limit, len(all))
	out.Images = all[offset:end]
	if end < len(all) {
		out.Next = end
	}
	return out, nil
}
func (s Store) Open(name string) (*os.File, string, error) {
	if !valid(name) {
		return nil, "", errors.New("invalid image name")
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	if _, err := regular(root, name, maxImage); err != nil {
		return nil, "", err
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, "", err
	}
	config, format, err := image.DecodeConfig(io.LimitReader(f, maxImage+1))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > 32768 || config.Height > 32768 {
		f.Close()
		return nil, "", errors.New("invalid image content")
	}
	mime := "image/" + format
	if format != "png" && format != "jpeg" && format != "webp" {
		f.Close()
		return nil, "", errors.New("unsupported image content")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, "", err
	}
	return f, mime, nil
}
func (s Store) Prompt(name string) (*string, error) {
	if !valid(name) {
		return nil, errors.New("invalid image name")
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if _, err := regular(root, name, maxImage); err != nil {
		return nil, err
	}
	meta := strings.TrimSuffix(name, filepath.Ext(name)) + ".json"
	if _, err := regular(root, meta, 256<<10); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	f, err := root.Open(meta)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (256<<10)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 256<<10 {
		return nil, errors.New("metadata exceeds size limit")
	}
	var value struct {
		Prompt *string `json:"prompt"`
	}
	if err := json.Unmarshal(b, &value); err != nil {
		return nil, errors.New("invalid image metadata")
	}
	return value.Prompt, nil
}
func (s Store) Delete(name string) error {
	if !valid(name) {
		return errors.New("invalid image name")
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := regular(root, name, maxImage); err != nil {
		return err
	}
	meta := strings.TrimSuffix(name, filepath.Ext(name)) + ".json"
	_, metaErr := regular(root, meta, 256<<10)
	if metaErr != nil && !errors.Is(metaErr, os.ErrNotExist) {
		return metaErr
	}
	if err := root.Remove(name); err != nil {
		return err
	}
	if metaErr == nil {
		if err := root.Remove(meta); err != nil {
			return fmt.Errorf("image removed; metadata removal failed: %w", err)
		}
	}
	return nil
}
