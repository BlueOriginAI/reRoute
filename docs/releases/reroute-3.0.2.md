# reRoute 3.0.2

The desktop product is now reRoute. Window, account/subscription and MCP copy,
macOS app/DMG names, Windows metadata, product pages and download asset names use
the new brand. Compatibility model/MCP IDs and existing provider settings remain.

reRoute Pro uses its own account billing product, public desktop OAuth client,
callback port, credential namespace, lease cache and entitlement verification
key. A reRoute subscription cannot grant reRoute access. The server selects the
Stripe mode by the verified account ID; the browser cannot choose billing mode.
The established reRoute subscription services and released installers are preserved.

Validation before packaging: 59 Node release/site/branding checks, targeted Go
GUI/update/account/entitlement checks, and the independently deployed billing and
SaaS contract regressions passed. Actual payment acceptance remains separate from
signed lease and checkout-link verification. macOS packages require Developer ID
signing, Apple notarization/stapling, mounted-image checks and final SHA-256.
