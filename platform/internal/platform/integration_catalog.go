package platform

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/poligon/platform/contracts"
)

const (
	Environment21ID = "a0000000-0000-4000-8000-000000000001"
	Environment22ID = "2b378af7-6084-49e7-8997-914afc1131ae"
)

// IntegrationCatalog is the published registration fixture, not a dynamic provider
// discovery response. Existing immutable builtin IDs retain their definitions.
func IntegrationCatalog() (Object, error) { return readCatalog("catalog/integration.v1.json", 1) }

// IntegrationCatalog22 adds the Environment version with initial orders. The v1 file is
// left byte for byte because Intelligence pins its checksum.
func IntegrationCatalog22() (Object, error) { return readCatalog("catalog/integration.v2.json", 2) }

func readCatalog(name string, schema int) (Object, error) {
	raw, e := contracts.Files.ReadFile(name)
	if e != nil {
		return nil, e
	}
	catalog := obj(raw)
	if integer(catalog, "schema_version", 0) != schema {
		return nil, invalid("Unsupported integration catalog")
	}
	rows, ok := catalog["versions"].([]any)
	if !ok || len(rows) != 3 {
		return nil, invalid("Integration catalog must contain three versions")
	}
	ids, kinds := map[string]bool{}, map[string]bool{}
	for _, raw := range rows {
		v, ok := raw.(map[string]any)
		if !ok {
			return nil, invalid("Invalid catalog version")
		}
		id, kind := str(v, "id"), str(v, "kind")
		if !validID(id) || ids[id] || kinds[kind] || (kind != "environment" && kind != "simulator" && kind != "evaluator") {
			return nil, invalid("Invalid or duplicate catalog version")
		}
		ids[id], kinds[kind] = true, true
		_, h, e := canonical(v["definition"])
		if e != nil || h != str(v, "definition_sha256") {
			return nil, invalid("Catalog definition checksum mismatch")
		}
	}
	return catalog, nil
}
func (a *App) SeedIntegrationCatalog(ctx context.Context) error {
	for _, load := range []func() (Object, error){IntegrationCatalog, IntegrationCatalog22} {
		catalog, e := load()
		if e != nil {
			return e
		}
		var rows []Object
		if e = json.Unmarshal(encode(catalog["versions"]), &rows); e != nil {
			return e
		}
		if e = a.seedVersions(ctx, rows); e != nil {
			return e
		}
	}
	return nil
}

func catalogEntry(catalog Object, kind string) Object {
	for _, v := range objects(catalog["versions"]) {
		if str(v, "kind") == kind {
			return v
		}
	}
	return nil
}

// Each registered Environment ID has its own pinned hashes and capabilities.
func pinnedEnvironment(id string) (version, hashes, capabilities Object, err error) {
	old, e := IntegrationCatalog()
	if e != nil {
		return nil, nil, nil, e
	}
	if entry := catalogEntry(old, "environment"); str(entry, "id") == id {
		return entry, sub(sub(old, "provider_schema_hashes"), "environment"), nil, nil
	}
	current, e := IntegrationCatalog22()
	if e != nil {
		return nil, nil, nil, e
	}
	if entry := catalogEntry(current, "environment"); str(entry, "id") == id {
		capabilities = sub(sub(current, "environment_capabilities"), id)
		return entry, sub(capabilities, "schema_hashes"), capabilities, nil
	}
	return nil, nil, nil, providerMismatch("Environment version is not pinned in the provider contract")
}

func providerMismatch(msg string) error { return fail(503, "PROVIDER_VERSION_MISMATCH", msg) }

// Version IDs are meaningful only with the corresponding immutable definitions.
func (v *RemoteValidators) catalogVersion(ctx context.Context, project, id, kind string) (Object, error) {
	if v.Catalog == nil {
		return nil, fail(503, "DEPENDENCY_UNAVAILABLE", "Validator catalog is not configured")
	}
	if !validID(id) {
		return nil, invalid("Invalid catalog version ID")
	}
	return oneJSON(ctx, v.Catalog, "SELECT to_jsonb(v) FROM versions v WHERE id=$1 AND kind=$2 AND status='published' AND (project_id IS NULL OR project_id=$3)", id, kind, project)
}
func (v *RemoteValidators) checkCapability(ctx context.Context, connName string, scenario, version Object) error {
	conn, path := v.Environment, environmentCapabilities
	if connName == "intelligence" {
		conn, path = v.Intelligence, intelligenceCapabilities
	}
	response, e := v.call(ctx, conn, path, Object{"version_id": version["id"], "kind": version["kind"], "modality": scenario["modality"], "scenario": scenario})
	if e != nil {
		return e
	}
	supported, ok := response["supported"].(bool)
	if !ok {
		return fail(503, "INVALID_PROVIDER_RESPONSE", "Capability response lacks supported flag")
	}
	if !supported {
		return invalid("Capability is not supported: " + str(version, "kind"))
	}
	if connName == "environment" {
		return checkEnvironment(response, version, scenario)
	}
	return checkIntelligence(response, version)
}

func checkHashes(expected, actual Object) error {
	for name, want := range expected {
		if actual[name] != want {
			return providerMismatch("Provider schema hash differs from pinned contract")
		}
	}
	return nil
}

func definitionHash(version Object) (string, error) {
	_, h, e := canonical(sub(version, "definition"))
	if e != nil || h != str(version, "definition_sha256") {
		return "", conflict("Published definition hash mismatch")
	}
	return h, nil
}

func sortedStrings(v any) []string {
	out := stringsOf(v)
	sort.Strings(out)
	return out
}

func checkEnvironment(response, version, scenario Object) error {
	pinned, hashes, capabilities, e := pinnedEnvironment(str(version, "id"))
	if e != nil {
		return e
	}
	if e = checkHashes(hashes, sub(response, "schema_hashes")); e != nil {
		return e
	}
	h, e := definitionHash(version)
	if e != nil {
		return e
	}
	if h != str(pinned, "definition_sha256") {
		return providerMismatch("Environment definition differs from pinned provider contract")
	}
	initialOrders := false
	if capabilities != nil {
		initialOrders, _ = response["initial_orders"].(bool)
		if initialOrders != capabilities["initial_orders"].(bool) {
			return providerMismatch("Environment initial_orders differs from the registered version")
		}
		for _, field := range []string{"tools", "faults"} {
			if string(encode(sortedStrings(response[field]))) != string(encode(sortedStrings(capabilities[field]))) {
				return providerMismatch("Environment " + field + " differ from the registered version")
			}
		}
	}
	if orders, ok := sub(scenario, "initial_fixture")["orders"].([]any); ok && len(orders) > 0 && !initialOrders {
		return invalidAt("/initial_fixture/orders", "INITIAL_ORDERS_UNSUPPORTED", "Выбранная версия среды не поддерживает исходные заявки")
	}
	return nil
}

func checkIntelligence(response, version Object) error {
	catalog, e := IntegrationCatalog()
	if e != nil {
		return e
	}
	if e = checkHashes(sub(sub(catalog, "provider_schema_hashes"), "intelligence"), sub(response, "schema_hashes")); e != nil {
		return e
	}
	expected, e := definitionHash(version)
	if e != nil {
		return e
	}
	actual := sub(response, "definition")
	_, actualHash, e := canonical(actual)
	if actual == nil || e != nil || actualHash != expected || str(response, "definition_sha256") != expected || str(response, "capability_version") != str(sub(version, "definition"), "capability_version") {
		return providerMismatch("Provider definition differs from registered version")
	}
	return nil
}

// evidenceKinds are the materials the current execution chain registers for a session.
var evidenceKinds = []string{"conversation", "tool_calls", "environment_snapshot", "environment_audit"}

// Capabilities merges both providers into the CapabilitySet used for planning. A draft has
// no scenario yet, so scenario complaints are ignored while versions, definitions and
// schema hashes must still match the registered catalog.
func (v *RemoteValidators) Capabilities(ctx context.Context, project, environmentID string) (Object, error) {
	catalog, e := IntegrationCatalog22()
	if e != nil {
		return nil, e
	}
	environment, e := v.catalogVersion(ctx, project, environmentID, "environment")
	if e != nil {
		return nil, e
	}
	response, e := v.discover(ctx, v.Environment, environmentCapabilities, Object{"version_id": environmentID, "kind": "environment", "modality": "text", "scenario": Object{"environment_version_id": environmentID}})
	if e != nil {
		return nil, e
	}
	if e = checkEnvironment(response, environment, Object{}); e != nil {
		return nil, e
	}
	set := Object{"environment_version_id": environmentID, "initial_orders": false, "tools": stringsOf(response["tools"]), "faults": stringsOf(response["faults"]), "evidence": evidenceKinds}
	if ready, _ := response["initial_orders"].(bool); ready {
		set["initial_orders"] = true
	}
	if set["tools"].([]string) == nil || len(set["tools"].([]string)) == 0 {
		// The first Environment version does not publish its fixed tool list.
		known := sub(sub(catalog, "environment_capabilities"), Environment22ID)
		set["tools"], set["faults"] = stringsOf(known["tools"]), stringsOf(known["faults"])
	}
	for _, kind := range []string{"simulator", "evaluator"} {
		id := str(catalogEntry(catalog, kind), "id")
		version, e := v.catalogVersion(ctx, project, id, kind)
		if e != nil {
			return nil, e
		}
		response, e = v.discover(ctx, v.Intelligence, intelligenceCapabilities, Object{"version_id": id, "kind": kind, "modality": "text", "scenario": Object{}})
		if e != nil {
			return nil, e
		}
		if e = checkIntelligence(response, version); e != nil {
			return nil, e
		}
		set[kind+"_version_id"] = id
		if kind == "evaluator" {
			definition := sub(version, "definition")
			set["rules"] = append(stringsOf(definition["required_rules"]), stringsOf(definition["advisory_rules"])...)
		}
	}
	return obj(encode(set)), nil
}
