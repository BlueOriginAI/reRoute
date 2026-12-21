//go:build windows

package securestore

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

var credentialDLL = windows.NewLazySystemDLL("advapi32.dll")
var credentialRead = credentialDLL.NewProc("CredReadW")
var credentialWrite = credentialDLL.NewProc("CredWriteW")
var credentialDelete = credentialDLL.NewProc("CredDeleteW")
var credentialFree = credentialDLL.NewProc("CredFree")

type windowsCredential struct {
	Flags          uint32
	Type           uint32
	TargetName     *uint16
	Comment        *uint16
	LastWritten    windows.Filetime
	BlobSize       uint32
	Blob           *byte
	Persist        uint32
	AttributeCount uint32
	Attributes     uintptr
	TargetAlias    *uint16
	UserName       *uint16
}

func credentialTarget(service, account string) (*uint16, error) {
	if service == "" || account == "" {
		return nil, errors.New("invalid credential identifier")
	}
	// keyring-rs 3.6.3 uses user.service and a UTF-16LE password blob.
	return windows.UTF16PtrFromString(account + "." + service)
}
func windowsError(err error) error {
	if errors.Is(err, syscall.Errno(1168)) {
		return ErrNotFound
	}
	return fmt.Errorf("system credential storage: %w", err)
}
func (System) Read(service, account string) ([]byte, error) {
	target, err := credentialTarget(service, account)
	if err != nil {
		return nil, err
	}
	var cred *windowsCredential
	ok, _, callErr := credentialRead.Call(uintptr(unsafe.Pointer(target)), 1, 0, uintptr(unsafe.Pointer(&cred)))
	if ok == 0 {
		return nil, windowsError(callErr)
	}
	defer credentialFree.Call(uintptr(unsafe.Pointer(cred)))
	if cred == nil || cred.BlobSize > 1<<20 {
		return nil, errors.New("invalid system credential")
	}
	if cred.BlobSize%2 != 0 {
		return nil, errors.New("invalid UTF-16 credential")
	}
	blob := unsafe.Slice(cred.Blob, int(cred.BlobSize))
	words := make([]uint16, len(blob)/2)
	for i := range words {
		words[i] = binary.LittleEndian.Uint16(blob[i*2:])
	}
	return []byte(string(utf16.Decode(words))), nil
}
func (System) Write(service, account string, data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("credential must be UTF-8")
	}
	words := utf16.Encode([]rune(string(data)))
	blob := make([]byte, len(words)*2)
	for i, v := range words {
		binary.LittleEndian.PutUint16(blob[i*2:], v)
	}
	data = blob
	if len(data) > 2560 {
		return errors.New("credential exceeds Windows credential size limit")
	}
	target, err := credentialTarget(service, account)
	if err != nil {
		return err
	}
	user, err := windows.UTF16PtrFromString(account)
	if err != nil {
		return err
	}
	cred := windowsCredential{Type: 1, TargetName: target, Persist: 2, UserName: user, BlobSize: uint32(len(data))}
	if len(data) > 0 {
		cred.Blob = &data[0]
	}
	ok, _, callErr := credentialWrite.Call(uintptr(unsafe.Pointer(&cred)), 0)
	runtime.KeepAlive(data)
	if ok == 0 {
		return windowsError(callErr)
	}
	return nil
}
func (System) Delete(service, account string) error {
	target, err := credentialTarget(service, account)
	if err != nil {
		return err
	}
	ok, _, callErr := credentialDelete.Call(uintptr(unsafe.Pointer(target)), 1, 0)
	if ok == 0 {
		err := windowsError(callErr)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	return nil
}
