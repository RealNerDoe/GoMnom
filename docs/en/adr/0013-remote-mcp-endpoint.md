# ADR 0013: Remote MCP endpoint

- **Status:** Accepted
- **Date:** 2026-12-07

## Context

GoMnom shipped an MCP server only as `gomnom mcp --url <instance>`. It speaks stdio: the MCP client starts it as a local process (in practice a Docker container), and it calls the HTTP API with a service account token. That works for Claude Code and other desktop clients, but:

- **Web clients cannot start local processes.** ChatGPT and Claude in the browser only reach MCP servers over HTTPS, and they sign in with OAuth; they do not take a pasted bearer token.
- Even for Claude Code, Docker in between is a detour: an image to pull, a container per session, network settings for local instances.
- Copying long-lived tokens into client configs is the weakest part of the setup.
- The agent could only work on scheduled jobs. Proposing and adding recipes from a chat ("three pumpkin dishes we don't have yet") was not possible, although that is the main use case.

## Decision

### Endpoint and tools

- GoMnom serves MCP itself at **`/mcp`** over **Streamable HTTP**. It answers every request with a single JSON object, keeps no sessions and opens no server-initiated streams (`GET` and `DELETE` answer 405). It negotiates the protocol revisions 2024-11-05 to 2025-11-25.
- Tools:
  - jobs, as before: `claim_job`, `get_result_schema`, `heartbeat_job`, `complete_job`, `fail_job`;
  - recipes and catalog: `search_recipes`, `get_recipe`, `search_ingredients`, `add_recipe`.
- `tools/list` shows only the tools the token's scopes allow.
- Every tool runs as an in-process request against the REST API with the caller's token. Scopes, roles, validation and audit are therefore exactly those of the API; the MCP layer holds no rules of its own except that `add_recipe` requires a catalog ingredient on every line. (Since 1.0.0-rc13, `add_recipe` accepts lines outside the catalog like a URL import; they stay unmapped and the tool result names them.)
- Recipes added through MCP go into the household's collection, marked as added by an agent (origin `agent`), and can be proposed from the next weekly vote on. A running vote does not change.
- The stdio server `gomnom mcp` stays and offers the same tools.

### Sign-in

GoMnom is its own OAuth 2.1 authorization server:

- **Discovery:** protected resource metadata (RFC 9728) at `/.well-known/oauth-protected-resource` and `…/mcp`, and authorization server metadata (RFC 8414). A request without a token gets 401 with `resource_metadata`.
- **Clients:** every client is treated as a public client with PKCE (`token_endpoint_auth_method: none`), whatever it declares; a secret sent with the token request is ignored (RFC 7591 lets the server decide). Unusable redirect URIs and grant types in the metadata are ignored, not rejected. Clients are known in one of two ways:
  - client ID metadata documents: the client ID is an https URL, fetched with the SSRF-safe fetcher and cached for a day;
  - dynamic client registration (RFC 7591): rate-limited, at most 1000 clients, and clients without a grant are removed after 30 days.
- **Redirect URIs:** https, or http on loopback (ports may vary there, RFC 8252); no custom schemes, no fragments.
- **Flow:** authorization code with PKCE (S256 only), `state`, `iss` in the response (RFC 9207). The resource indicator (RFC 8707) is checked when sent.
  - `/oauth/authorize` stores the request for ten minutes and sends the browser to the consent page `/connect` in the PWA, after sign-in if needed.
  - Problems with the client or its redirect URI are shown there, never redirected.
- **Consent:** the person picks **one household** and the permissions.
  - Offered are `recipes:read`, `recipes:write`, `jobs:claim` and `jobs:complete`.
  - The job permissions need owner or admin.
  - The page says that the name comes from the app itself and shows where the browser returns.
- **Acting on behalf of the person:** a connected app acts as the person who consented, in that household, with the consented scopes, and never beyond the person's role.
  - The role is checked on every call. Losing owner or admin closes the job tools at once; leaving the household ends the connection.
  - The audit log names the person and the app (`via`).
- **Tokens:**
  - Codes are valid for five minutes and can be used once; a replayed code revokes the grant.
  - Access tokens (`gmo_…`) are valid for one hour and bound to `/mcp`; the REST API refuses them.
  - Refresh tokens (`gmr_…`) are valid for 30 days and rotate on every use; reusing an old one revokes the grant.
  - Revocation follows RFC 7009.
  - Only hashes are stored (migration 0020).
- **Connected apps:** every person sees and disconnects their own under *Account*. Owners and admins see and disconnect those of the household under *Integrations*. The connections are part of the account export.
- **Service account tokens** (`gmn_…`) keep working as bearer tokens at `/mcp`, so Claude Code and server agents can connect without a browser.

### Operation

- **On by default** when `GOMNOM_PUBLIC_BASE_URL` is https (or a loopback address for local tests) and a PWA serves the consent page. `GOMNOM_MCP_HTTP_ENABLED=false` turns it off.
- `Origin` is checked at `/mcp` (DNS rebinding). Rate limits apply per token (tool calls) and per address (registration, token endpoint).
- The HTTP metrics carry the routes `mcp` and `POST /oauth/token` and the other OAuth routes.
- `GET /api/v1/system/info` reports the endpoint as `mcpUrl`; the PWA shows it under *Integrations*.
- The service worker never answers `/oauth/`, `/mcp` and `/.well-known/` from its cache.

## Consequences

- ChatGPT, Claude in the browser and Claude Code connect with only the address; recipes can be proposed and added from a chat. The guide [ai-apps.md](../ai-apps.md) describes the setup.
- GoMnom gains an authorization server and with it new attack surface: redirect URIs, PKCE, token binding, consent and revocation. They are covered by tests (`internal/httpapi/mcp_test.go`, `internal/service/oauth_test.go`, `web/e2e/mcp.spec.ts`) and belong to every future security review. Existing OIDC sign-in (ADR 0009) is unaffected; there GoMnom is the client, here it is the server.
- Reverse proxies must pass `/mcp`, `/oauth/` and `/.well-known/` to GoMnom; a proxy for the whole host does that already. Because the endpoint answers plain JSON, no streaming settings are needed.
- More tools (e.g. read the meal plan or the shopping list) can use the same endpoint later; each needs its own scope and decision.
