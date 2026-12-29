// Package ynf holds what the whole module shares: the published JSON schemas, the telemetry registry and the version.
package ynf

import "embed"

// LanesSchema is docs/schema/lanes.schema.json, the schema for .agents/factory/lanes.yaml.
//
//go:embed docs/schema/lanes.schema.json
var LanesSchema []byte

// ConfigSchema is docs/schema/config.schema.json, the schema for ynf's own config.yaml.
//
//go:embed docs/schema/config.schema.json
var ConfigSchema []byte

// FactorySchema is docs/schema/factory.schema.json, the schema for a configuration repository's
// .agents/factory/factory.yaml.
//
//go:embed docs/schema/factory.schema.json
var FactorySchema []byte

// CommandTrackerSchema is docs/schema/command-tracker.schema.json, the JSON a command tracker's
// command reads on stdin and writes on stdout.
//
//go:embed docs/schema/command-tracker.schema.json
var CommandTrackerSchema []byte

// Version is set at build time with -ldflags "-X github.com/eyelock/ynf.Version=...".
var Version = "dev"

// TelemetryRegistry is telemetry/registry, ynf's OpenTelemetry Weaver registry (ynr ADR-007): the
// names ynf emits under the ynf. prefix. `ynf telemetry registry --format json` prints it.
//
//go:embed telemetry/registry/*.yaml
var TelemetryRegistry embed.FS
