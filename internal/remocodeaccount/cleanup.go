package remocodeaccount

import "context"

// A token that could not be safely stored must not leave an unowned grant.
// Failure is not advertised as successful revocation.
func (c *Client) discardIssued(ctx context.Context, t tokens) {
	if !validTokens(t) {
		return
	}
	_ = c.request(ctx, "/logout", map[string]string{"refreshToken": t.Refresh}, t.Access, nil)
}

// ForgetLocal removes this app's credentials only. It does not claim that an
// offline or unreachable server revoked the installation.
func (c *Client) ForgetLocal() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancelLocked()
	return c.changeCredentials(func() error { return c.store.Delete(service, credential) })
}
