package platform

import (
	"context"
	"encoding/json"

	"github.com/poligon/platform/contracts"
)

// IntegrationCatalog is the published registration fixture, not a dynamic provider
// discovery response. Existing immutable builtin IDs retain their definitions.
func IntegrationCatalog() (Object, error) {
	raw, e := contracts.Files.ReadFile("catalog/integration.v1.json")
	if e != nil {
		return nil, e
	}
	catalog := obj(raw)
	if integer(catalog, "schema_version", 0) != 1 {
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
	catalog, e := IntegrationCatalog()
	if e != nil {
		return e
	}
	var rows []Object
	if e = json.Unmarshal(encode(catalog["versions"]), &rows); e != nil {
		return e
	}
	return a.seedVersions(ctx, rows)
}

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
	conn, path := v.Environment, "/poligon.environment.v1.EnvironmentService/GetCapabilities"
	if connName == "intelligence" {
		conn, path = v.Intelligence, "/poligon.intelligence.v1.IntelligenceService/GetCapabilities"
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
	hashes := sub(response, "schema_hashes")
	catalog, e := IntegrationCatalog()
	if e != nil {
		return e
	}
	expected := sub(sub(catalog, "provider_schema_hashes"), connName)
	for name, want := range expected {
		if hashes[name] != want {
			return fail(503, "PROVIDER_VERSION_MISMATCH", "Provider schema hash differs from pinned contract")
		}
	}
	definition := sub(version, "definition")
	_, expectedHash, e := canonical(definition)
	if e != nil || expectedHash != str(version, "definition_sha256") {
		return conflict("Published definition hash mismatch")
	}
	if connName == "environment" {
		for _, raw := range catalog["versions"].([]any) {
			pinned := raw.(map[string]any)
			if str(pinned, "kind") == "environment" && (pinned["id"] != version["id"] || str(pinned, "definition_sha256") != expectedHash) {
				return fail(503, "PROVIDER_VERSION_MISMATCH", "Environment definition differs from pinned provider contract")
			}
		}
	}
	if connName == "intelligence" {
		actual := sub(response, "definition")
		_, actualHash, e := canonical(actual)
		if actual == nil || e != nil || actualHash != expectedHash || str(response, "definition_sha256") != expectedHash || str(response, "capability_version") != str(definition, "capability_version") {
			return fail(503, "PROVIDER_VERSION_MISMATCH", "Provider definition differs from registered version")
		}
	}
	return nil
}
