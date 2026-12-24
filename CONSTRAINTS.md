# Constraints

- Max 2 levels of control-flow nesting per function: use guard clauses, early returns, and extracted functions. Schema-mandated nesting in declarative files (Terraform/HCL, YAML) is exempt.
- Optimise for human readers and small git diffs; avoid clever one-liners (nested comprehensions, chained ternaries).
- One item per line for multiple arguments, entries, imports, or conditions; use trailing commas.
- Choose the simplest solution that fits the framework; add nothing beyond the request.
- Before implementing, challenge the request if a simpler solution or fewer features fit the architecture or framework better; propose the alternative briefly, then follow the user's choice.
- Self-explanatory names over comments; comment only non-obvious intent and cryptic notation (regex, crontab).
- Prefer established libraries over custom code.
- MUST use telemetry for logs and metrics (see `compose.obs.yml`)
- Follow the examples from qdrant webpage for related challenges
- Do not implement anything before the user confirms the proposal
- Read-only tools must not import `golang/internal/nats`: its `init` creates and updates streams
- The message browser keeps no state on the server or in NATS; browser `localStorage` is allowed
- The message browser takes tags only from the NATS message (`keywords`); no other source
- In dashboards, always label NATS consumers with their stream: `<stream>/<consumer>` (many consumers are named `default`)
- Set NATS delivery policy and filter subject per consumer, never in shared defaults: an existing consumer rejects a changed policy
- MUST use apple container. services in `compose.machine.yml` are in a container machine `news-analysis`. Other services mentioned in `compose.yml` are standalone container services.
- Never use IP addresses when referencing other services because they change.
- the three services news-search, message-browser and third-party raindrop.io work in perfect harmony together, and link to each other when it makes sense.
