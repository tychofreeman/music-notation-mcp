// Package core turns a JSON score description into a MuseScore file. The
// command line and the MCP server are thin layers over it.
package core

import _ "embed"

// Format documents the description format, for people and for Claude.
//
//go:embed format.md
var Format string
