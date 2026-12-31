package contracts

import "embed"

//go:embed schemas/*.json catalog/*.json openapi/platform.v2.json openapi/agent.delivery.v1.json
var Files embed.FS

// Examples are the published 2.2 messages. Only tests and the contract double use them.
//
//go:embed fixtures/v22/*.json
var Examples embed.FS
