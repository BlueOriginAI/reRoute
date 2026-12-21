// Package rerouteapp wires reRoute's account, billing, image, and remote tunnel
// services into the desktop application.
package rerouteapp

import (
	"errors"
	"path/filepath"
	"sync"

	"github.com/remocode/reroute/internal/access"
	"github.com/remocode/reroute/internal/appdir"
	"github.com/remocode/reroute/internal/entitlement"
	"github.com/remocode/reroute/internal/gallery"
	"github.com/remocode/reroute/internal/gateway"
	"github.com/remocode/reroute/internal/remocodeaccount"
	"github.com/remocode/reroute/internal/rerouteimages"
	"github.com/remocode/reroute/internal/securestore"
	"github.com/remocode/reroute/internal/tunnel"
)

var once sync.Once
var billing *entitlement.Service
var account *remocodeaccount.Client
var tunnelMgr *tunnel.Manager

func Directory() string                { return filepath.Join(appdir.Config(), "commercial") }
func Billing() *entitlement.Service    { initServices(); return billing }
func Account() *remocodeaccount.Client { initServices(); return account }
func Tunnel() *tunnel.Manager          { initServices(); return tunnelMgr }

func initServices() {
	once.Do(func() {
		billing = entitlement.Device()
		account = remocodeaccount.Desktop()
		mgr, err := tunnel.NewManager(tunnel.Config{
			BaseDir:     filepath.Join(appdir.Config(), "commercial-reroute"),
			Store:       securestore.File{Dir: filepath.Join(appdir.Config(), "account-private")},
			Account:     account,
			Entitlement: billing,
		})
		if err == nil {
			tunnelMgr = mgr
		}
	})
}

func Images() (*rerouteimages.Engine, error) {
	dir, err := gallery.DefaultDirectory()
	if err != nil {
		return nil, err
	}
	e := rerouteimages.New(dir)
	e.Settings = func() (rerouteimages.Settings, error) { return rerouteimages.ReadSettings(Directory()) }
	e.Endpoint = func() (string, string, error) {
		keys, err := access.Export()
		if err != nil {
			return "", "", err
		}
		for _, key := range keys {
			if !key.Off && key.Secret != "" {
				return gateway.URL(), key.Secret, nil
			}
		}
		return "", "", errors.New("enable a gateway API key before using the advanced image MCP")
	}
	return e, nil
}
