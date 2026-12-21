// Package securestore provides explicit system and private-file credential stores.
// Store selection is explicit; a failed backend never falls back to another one.
package securestore

import "errors"

var ErrNotFound = errors.New("credential not found")
var ErrUnavailable = errors.New("system credential storage is unavailable")

type Store interface {
	Read(service, account string) ([]byte, error)
	Write(service, account string, data []byte) error
	Delete(service, account string) error
}

type System struct{}
