### 1. Authentication Setup

Open up your Slack in your browser and login.

#### Option: Use the OAuth Authorization Code Flow (recommended)

1. Go to [api.slack.com/apps](https://api.slack.com/apps) and create a new app (or reuse an existing one).
2. Under "OAuth & Permissions", add the following user scopes:
    - `channels:history` - View messages in public channels
    - `channels:read` - View basic information about public channels
    - `groups:history` - View messages in private channels
    - `groups:read` - View basic information about private channels
    - `im:history` - View messages in direct messages.
    - `im:read` - View basic information about direct messages
    - `im:write` - Start direct messages with people on a user’s behalf (new since `v1.1.18`)
    - `mpim:history` - View messages in group direct messages
    - `mpim:read` - View basic information about group direct messages
    - `mpim:write` - Start group direct messages with people on a user’s behalf (new since `v1.1.18`)
    - `users:read` - View people in a workspace.
    - `chat:write` - Send messages on a user’s behalf. (new since `v1.1.18`)
    - `search:read` - Search a workspace’s content. (new since `v1.1.18`)
3. In the same page, add `http://localhost:8765/slack/oauth/callback` to the Redirect URLs. If you change the host or port via `SLACK_MCP_OAUTH_HOST`, `SLACK_MCP_OAUTH_BIND`, or `SLACK_MCP_OAUTH_PORT`, register the matching URL here.
4. Set the credentials before starting the server:
   ```bash
   export SLACK_MCP_CLIENT_ID=your_client_id
   export SLACK_MCP_CLIENT_SECRET=your_client_secret
   ```
   > Running in Docker or another container? Set `SLACK_MCP_OAUTH_BIND=0.0.0.0` and publish port `8765` (or your custom port) so your browser can reach the callback server.
5. Start the Slack MCP server. It will print an authorization URL—open it in your browser, approve the app, and wait for the success message. The server automatically caches the resulting `xoxp-` token for the current session.

> If you can’t register a redirect URL or prefer not to create a Slack app, continue with the manual token extraction steps below.

#### Lookup `SLACK_MCP_XOXC_TOKEN`

- Open your browser's Developer Console.
- In Firefox, under `Tools -> Browser Tools -> Web Developer tools` in the menu bar
- In Chrome, click the "three dots" button to the right of the URL Bar, then select
  `More Tools -> Developer Tools`
- Switch to the console tab.
- Type "allow pasting" and press ENTER.
- Paste the following snippet and press ENTER to execute:
  `JSON.parse(localStorage.localConfig_v2).teams[document.location.pathname.match(/^\/client\/([A-Z0-9]+)/)[1]].token`

Token value is printed right after the executed command (it starts with
`xoxc-`), save it somewhere for now.

#### Lookup `SLACK_MCP_XOXD_TOKEN`

- Switch to "Application" tab and select "Cookies" in the left navigation pane.
- Find the cookie with the name `d`.  That's right, just the letter `d`.
- Double-click the Value of this cookie.
- Press Ctrl+C or Cmd+C to copy it's value to clipboard.
- Save it for later.

#### Alternative: Using `SLACK_MCP_XOXP_TOKEN` (User OAuth)

Instead of using browser-based tokens (`xoxc`/`xoxd`), you can still manage the User OAuth token manually:

1. Create or reuse the Slack app configured with the scopes listed above and install it to your workspace.
2. Copy the "User OAuth Token" (starts with `xoxp-`) from the Slack app settings.
3. Export it as `SLACK_MCP_XOXP_TOKEN` before starting the Slack MCP server.

> **Note**: You only need **either** XOXP token **or** both XOXC/XOXD tokens. XOXP user tokens are more secure and don't require browser session extraction.

See next: [Installation](02-installation.md)
