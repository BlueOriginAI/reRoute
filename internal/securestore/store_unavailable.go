//go:build (!darwin && !windows) || (darwin && !cgo)

package securestore

func (System) Read(service, account string) ([]byte, error)     { return nil, ErrUnavailable }
func (System) Write(service, account string, data []byte) error { return ErrUnavailable }
func (System) Delete(service, account string) error             { return ErrUnavailable }
