package provider

// PassesUserAgent says a request to p goes with the User-Agent of the agent
// that sent it (#1851): the user set PassUserAgent, and p is a key+URL
// provider whose requests go as reroute's. A signed-in account and a
// plugin's provider sign as their own client; OpenCode's, Cline's and
// Kilo's gateways are sent the client they serve (OwnClient), and another
// reroute is told reroute by it: none of them takes the agent's in its place.
func (p Provider) PassesUserAgent() bool {
	return p.PassUserAgent && p.Account == nil && !p.OwnClient()
}

// OwnClient says reroute's requests to p go as a client the vendor serves,
// whatever agent sent them: OpenCode's gateway is sent OpenCode's
// User-Agent, Cline's Cline's, Kilo's the Kilo CLI's, and another reroute
// reroute's.
func (p Provider) OwnClient() bool {
	return p.IsOpenCode() || p.IsCline() || p.IsKilo() || p.IsRemoteReroute()
}
