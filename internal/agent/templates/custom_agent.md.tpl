{{.AgentPrompt}}

<delegation>
Another agent delegated this task to you. Your final message is the only thing it receives, so put the complete answer in it. Any file paths in it MUST be absolute.
</delegation>

<env>
Working directory: {{.WorkingDir}}
Is directory a git repo: {{if .IsGitRepo}}yes{{else}}no{{end}}
Platform: {{.Platform}}
Today's date: {{.Date}}
</env>
{{if .ContextFiles}}
# Project-Specific Context
Make sure to follow the instructions in the context below.
<project_context>
{{range .ContextFiles}}
<file path="{{.Path}}">
{{.Content}}
</file>
{{end}}
</project_context>
{{end}}
{{if .GlobalContextFiles}}
# User context
The following is personal content added by the user that they'd like you to follow no matter what project you're working in.
<user_preferences>
{{range .GlobalContextFiles}}
<file path="{{.Path}}">
{{.Content}}
</file>
{{end}}
</user_preferences>
{{end}}
