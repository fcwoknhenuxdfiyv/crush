# Agents

Crush can hand part of a task to a **sub-agent**: a separate conversation with
its own instructions and model, whose final message comes back as the result.
Out of the box there is one, a read-only search agent. Agent files let you add
your own, for example an agent that handles Terraform work on a model you
picked for that domain.

## Agent files

An agent is a Markdown file with YAML front matter. The body is the agent's
system prompt.

```markdown
---
name: terraform
description: Use for Terraform provider and HCL work.
model: copilot/gpt-6.1-sol
reasoning_effort: high
---

You are a Terraform specialist. Work from the provider source in this
repository, and quote the schema you relied on.
```

| Field              | Required | Meaning                                                                                                       |
| ------------------ | -------- | ------------------------------------------------------------------------------------------------------------- |
| `description`      | yes      | When to use the agent. The main agent reads this to decide whether to delegate, so say what the agent is for. |
| `name`             | no       | Letters, digits and single hyphens. Defaults to the file name. `coder`, `plan` and `task` are reserved.       |
| `model`            | no       | `provider/model`, or the `large` or `small` slot. Defaults to `large`, the model the main agent uses.         |
| `reasoning_effort` | no       | Reasoning level for a `provider/model` model. Defaults to the model's own default.                            |

There is no `tools` field. An agent file says who the agent is and which model
it runs on; what it may do is decided by the mode it is launched from and by
your hooks (see below). Other fields, such as a `tools` list carried over from
another harness, are ignored with a warning in the logs.

A file that cannot be used (no description, no prompt, a bad model) is skipped
with a warning in the logs; the other agents still load.

### Where they live

| Location                                 | Scope                              |
| ---------------------------------------- | ---------------------------------- |
| `~/.config/crush/agents/*.md`            | Every project                      |
| `<git root>/.crush/agents/*.md`          | The repository                     |
| `<working directory>/.crush/agents/*.md` | The directory Crush was started in |

The more specific location wins when two files define the same name. Agent
files are read at startup and when the config is reloaded.

## How an agent is launched

The main agent's `agent` tool lists every agent with its description. It
launches one by name when a task matches, and the built-in search agent when no
name is given. You can also ask for one directly: "have the terraform agent
fix this".

Each launch is a fresh conversation in its own child session. The agent sees
its instructions, the working directory, and your project context files
(`AGENTS.md` and friends). It does not see the parent conversation, so the main
agent has to put everything the agent needs into the task. Only the agent's
final message comes back.

Spend is priced at the rates of the model the agent ran on and added to the
parent session.

Run `crush_info` (ask Crush "what agents do you have?") to see which agents
loaded and the model each one runs on.

## What an agent can do

An agent follows the mode of the agent that launched it:

| Launched from | The agent gets                                                          |
| ------------- | ----------------------------------------------------------------------- |
| Plan mode     | The plan agent's read-only tools, and no MCP servers.                   |
| Normal mode   | The main agent's tools and MCP servers, with the usual permission prompts. |
| Yolo mode     | The same tools, with no prompts.                                        |

In every mode an agent goes without the tools that launch further agents
(`agent`, `agentic_fetch`), ask you questions (`question`) or rename the
session. Tools you disabled with `permissions deny` stay disabled.

Permission prompts raised by an agent appear in the session that launched it.
`crush run` approves an agent's requests like it approves its own.

The built-in search agent is the exception: it stays read-only in every mode.

> [!WARNING]
> The main agent can launch several agents in one turn, and they run at the
> same time. Agents that edit the same files will trip over each other. The
> main agent is told not to do that, but nothing enforces it.

## Controlling agents with hooks

Hooks are how you narrow what an agent may do. Every tool hook runs for the
tool calls agents make, exactly as it does for the main agent, and is told
which agent is calling:

```bash
hook add PreToolUse \
  --matcher '^bash$' \
  --command "$PWD/.crush/hooks/bash-guard.sh"
```

```bash
# bash-guard.sh: only the release agent may push.
case "$CRUSH_AGENT:$CRUSH_TOOL_INPUT_COMMAND" in
  release:git\ push*) exit 0 ;;
  *:git\ push*)
    echo "only the release agent may push" >&2
    exit 2
    ;;
esac
```

To keep an agent read-only whatever mode it is launched from, deny its write
tools:

```bash
hook add PreToolUse \
  --matcher '^(bash|edit|multiedit|write|download)$' \
  --command '[ "$CRUSH_AGENT" != reviewer ] || { echo "the reviewer agent is read-only" >&2; exit 2; }'
```

A hook can block a tool but cannot hide it: the agent still sees the tool and
learns it is off limits when a call is denied.

| In the payload      | In the environment        | Value                                                                                         |
| ------------------- | ------------------------- | --------------------------------------------------------------------------------------------- |
| `agent`             | `CRUSH_AGENT`             | The agent making the call: `coder`, `plan`, `task`, `agentic_fetch`, or an agent file's name. |
| `session_id`        | `CRUSH_SESSION_ID`        | The session the call runs in. For an agent this is its own child session.                     |
| `parent_session_id` | `CRUSH_PARENT_SESSION_ID` | The session that launched the agent. Absent for the main agent.                               |

State you keep per session, such as a marker file that unlocks a tool, should
be keyed on the parent session when there is one, so that what the main session
unlocked also holds inside the agents it launches:

```bash
session=${CRUSH_PARENT_SESSION_ID:-$CRUSH_SESSION_ID}
```

A hook that halts the turn inside an agent ends the main agent's turn too.

See the [hooks guide](../hooks/) for everything else hooks can do.
