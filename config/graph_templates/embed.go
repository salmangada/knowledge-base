// Package graphtemplates embeds the section templates. A new
// domain is a new YAML file here, not new code.
package graphtemplates

import "embed"

//go:embed *.yaml
var FS embed.FS
