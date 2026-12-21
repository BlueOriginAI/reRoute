package tunnel

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

//go:embed connect-assets.json
var connectAssets []byte

func connectExecutable(ctx context.Context) (string, error) {
	if path := os.Getenv("REMOCODE_CONNECT_PATH"); path != "" {
		if !filepath.IsAbs(path) {
			return "", errors.New("connect helper requires an absolute path")
		}
		return path, nil
	}
	var m struct {
		Version string
		Assets  map[string]struct{ Name, SHA256 string }
	}
	if err := json.Unmarshal(connectAssets, &m); err != nil {
		return "", err
	}
	platform := map[string]string{"windows": "win32"}[runtime.GOOS]
	if platform == "" {
		platform = runtime.GOOS
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	asset, ok := m.Assets[platform+"-"+arch]
	if !ok {
		return "", errors.New("unsupported connect platform")
	}
	root := os.Getenv("REMOCODE_CONNECT_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".remocode-connect")
	}
	dir := filepath.Join(root, "tools", m.Version)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, asset.Name)
	verify := func(b []byte) bool { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) == asset.SHA256 }
	if b, err := os.ReadFile(path); err == nil && verify(b) {
		return path, nil
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://connect-assets.remocode.cc/"+m.Version+"/"+asset.Name, nil)
	if err != nil {
		return "", err
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return "", fmt.Errorf("connect release HTTP %d", r.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20+1))
	if err != nil || !verify(b) {
		return "", errors.New("connect release checksum mismatch")
	}
	f, err := os.CreateTemp(dir, ".install-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Chmod(0700)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		if b, e := os.ReadFile(path); e != nil || !verify(b) {
			return "", err
		}
	}
	return path, nil
}

type routeLease struct{ Grant, Group, Lease, Hostname string }

func (m *Manager) openSharedHost(ctx context.Context, token, account string, id Identity) (string, func(), <-chan error, error) {
	startup, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	exe, err := connectExecutable(startup)
	if err != nil {
		return "", nil, nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, nil, err
	}
	ok := false
	defer func() {
		if !ok {
			listener.Close()
		}
	}()
	port := listener.Addr().(*net.TCPAddr).Port
	proof, err := exec.CommandContext(startup, exe, "claim-v2", account, "reroute", id.DeviceID, fmt.Sprint(port)).Output()
	if err != nil {
		return "", nil, nil, err
	}
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return "", nil, nil, err
	}
	secret := hex.EncodeToString(key)
	relay, err := NewRelayServer(RelayConfig{Secret: []byte(secret)})
	if err != nil {
		return "", nil, nil, err
	}
	var route routeLease
	input := map[string]any{"instance": id.DeviceID, "port": port, "claim": json.RawMessage(proof), "ticketSecret": secret}
	if err = m.control.doJSON(startup, "POST", "/v1/tunnel/host/attach", token, input, &route); err != nil {
		return "", nil, nil, err
	}
	release := func() {
		c, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		_ = m.control.doJSON(c, "POST", "/v1/tunnel/host/release", token, map[string]string{"instance": id.DeviceID, "group": route.Group, "lease": route.Lease}, nil)
	}
	defer func() {
		if !ok {
			release()
		}
	}()
	cmd := exec.CommandContext(ctx, exe, "attach-v2", "managed", "auto")
	cmd.Env = append(os.Environ(), "REMOCODE_CONNECT_GRANT="+route.Grant)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		return "", nil, nil, err
	}
	done := make(chan error, 1)
	ready := make(chan error, 1)
	go func() {
		r := bufio.NewReader(out)
		line, e := r.ReadString('\n')
		if e == nil && line != fmt.Sprintln(cmd.Process.Pid) {
			e = errors.New("invalid connector acknowledgment")
		}
		ready <- e
		io.Copy(io.Discard, r)
		done <- cmd.Wait()
		close(done)
	}()
	select {
	case err = <-ready:
	case <-startup.Done():
		err = startup.Err()
	}
	if err != nil {
		stdin.Close()
		cmd.Process.Kill()
		<-done
		return "", nil, nil, err
	}
	server := &http.Server{Handler: relay, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	closeHost := func() { server.Close(); stdin.Close(); release() }
	ok = true
	return "http://" + listener.Addr().String(), closeHost, done, nil
}
