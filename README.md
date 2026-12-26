# MCP Server for Wailscord

This extension lets AI agents use your Discord account through [Wailscord](https://github.com/Wailscord/app). You choose what each agent can access. It works on desktop systems only, because Android can't run its server.

- Agents can do most of what you can: read and search messages, write their own, join voice and moderate servers.
- Agents can find public servers in Server Discovery and read them in preview mode without joining.
- Every agent connects with its own token, which you can edit or revoke at any time.
- You decide what a token can access, down to a single channel or conversation.
- You can make actions wait until you approve them in Wailscord.
- The settings page lists what agents did and what Wailscord refused.
- Agents can also use tools of other extensions, such as [Debug](https://github.com/Wailscord/debug-extension), if their token allows it.

## Install

In Wailscord, open Settings > Extensions > Browse, find MCP Server and install it.

## Connect an agent

1. Open Settings > MCP Server and choose Create Token.
2. Name the agent, review its access and choose Create.
3. Copy the token or a ready configuration. Wailscord shows the token only once.

For Claude Code, run:

```sh
claude mcp add --transport http wailscord http://127.0.0.1:6474/mcp --header "Authorization: Bearer <token>"
```

Other clients usually read JSON:

```json
{
  "mcpServers": {
    "wailscord": {
      "type": "http",
      "url": "http://127.0.0.1:6474/mcp",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

The server only accepts connections from your own computer. You can change its port and address in the settings of the extension. A token works while you are signed in to the account that created it.

## Access rules

| Access | What it allows |
|---|---|
| Read | See a server, channel or conversation and its messages |
| Write | Do what members do, such as sending messages and joining voice |
| Manage | Do what moderators do, such as editing channels or banning members |

A new token can read public channels, DMs with bots and settings. It can't read private channels or DMs with people, and it can't write or manage anything. Choose Deny by default to start without any access.

A new token can also preview public servers, but not join them. Joining needs Write under Joining and leaving servers. To stop previews too, block Preview server in Action Limits. Each agent has one preview open at a time, and it closes after 30 minutes.

The closest rule counts: a thread's rule comes before its channel's, then the category's and the server's. Allowing a server includes its private channels. Tools of other extensions need Read under Extensions. Write under Settings also lets an agent turn your installed extensions on or off and change their settings, but not install any or change this one. An agent can never do more than your own account.

Action Limits block single actions or make them ask first. They never add access.

To change the access to one place quickly, right-click a server, channel or conversation and choose MCP Access.

## Approvals

Set Write or Manage to Ask every time to review each action. Wailscord shows the action and its target, and you can deny it, approve it once, or approve everything from that agent for up to 12 hours. Closing the dialog keeps the request in Settings > MCP Server.

## Build

You need Go and Node.js 24.

```sh
npm install
npm run build
go tool wailscord-ext build
```

To try your build, choose Open extensions folder in Settings > Extensions and link the project into it:

```sh
ln -s "$PWD" "<extensions folder>/mcp"
```

Then choose Reload and turn the extension on. Run the tests with `npm test` and `go test ./...`.

## License

MIT. See [LICENSE](LICENSE).
