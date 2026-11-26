Get Crush's current runtime state: active model, provider, LSP/MCP status, skills, agents, hooks, permissions, and disabled tools. No parameters needed.

<usage>
- Shows active model and provider, LSP/MCP server status, skills,
  agents, hooks, permissions mode, disabled tools, and key options
- Use when diagnosing why something isn't working (missing diagnostics,
  provider errors, MCP disconnections)
- No parameters needed — always returns the full current state
</usage>

<tips>
- Check [lsp] and [mcp] sections for service health
- Check [providers] to see which providers are enabled and available
- Check [skills] to see which skills are available and whether they have been
  loaded this session
- Check [agents] to see which agents are defined by agent files, and the
  model each one runs on
- Check [hooks] to see which hook events are configured and whether the
  hook runner is active
- Pair with the crush-config skill to fix configuration issues
</tips>
