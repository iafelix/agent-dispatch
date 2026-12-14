// This file makes the web folder its own Go module, so go and golangci-lint skip it.
// Without it, Go code that some npm packages ship inside node_modules is linted as ours.
module agent-dispatch-web.invalid
