package contracts

import _ "embed"

//go:embed schemas/finalization.json
var FinalizationSchema []byte

//go:embed schemas/initial-orders.schema.json
var InitialOrdersSchema []byte
