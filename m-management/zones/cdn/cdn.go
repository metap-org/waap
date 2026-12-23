// Layer: APP · service. The CDN providers a zone can sit behind (ADR-0054): the operator's
// configuration, read once at start.

// Package cdn holds the CDN presets: for each provider the header it writes the client's address
// in and the ranges it connects from. They are the operator's (a YAML file, CDN_PRESETS_FILE),
// because providers change their ranges and every zone naming one must follow at once; a zone
// stores only the provider's name. The zone service checks a zone against them, the action
// cdnPresets serves them to the portal and the control plane, which merges the ranges into each
// zone's rule-set.
package cdn

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/metap-org/waap/m-management/zones/rules"
	"github.com/metap-org/waap/model"
)

// Providers are the named providers a preset may configure; custom has none.
var Providers = []string{model.CDNCloudflare, model.CDNFastly, model.CDNCloudFront}

// Presets are the configured providers, by name. The zero value has none: a zone behind a CDN then
// needs its own ranges.
type Presets struct {
	byName map[string]model.CDNPreset
}

var _ model.CDNPresetLookup = Presets{}

// CDNPreset is the preset of name, when one is configured.
func (p Presets) CDNPreset(name string) (model.CDNPreset, bool) {
	preset, ok := p.byName[name]
	return preset, ok
}

// All lists the configured presets in the order of Providers.
func (p Presets) All() []model.CDNPreset {
	out := []model.CDNPreset{}
	for _, name := range Providers {
		if preset, ok := p.byName[name]; ok {
			out = append(out, preset)
		}
	}
	return out
}

// Load reads the presets file at path; "" configures none. A file that cannot be read, or a preset
// that does not check out, fails the start: a wrong range would let anybody choose their address.
func Load(path string) (Presets, error) {
	if path == "" {
		return Presets{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Presets{}, fmt.Errorf("cdn presets: %w", err)
	}
	return Parse(raw)
}

// Parse reads presets from YAML: {presets: [{name, header, ranges, source, updatedAt}]}.
func Parse(raw []byte) (Presets, error) {
	var file struct {
		Presets []model.CDNPreset `yaml:"presets"`
	}
	if err := yaml.Unmarshal(raw, &file); err != nil {
		return Presets{}, fmt.Errorf("cdn presets: %w", err)
	}
	out := Presets{byName: map[string]model.CDNPreset{}}
	var problems []error
	for _, p := range file.Presets {
		if !slices.Contains(Providers, p.Name) {
			problems = append(problems, fmt.Errorf("%q is not a provider (%s)", p.Name,
				strings.Join(Providers, ", ")))
			continue
		}
		if _, dup := out.byName[p.Name]; dup {
			problems = append(problems, fmt.Errorf("%s is configured twice", p.Name))
			continue
		}
		if problem := rules.CheckClientIPHeader(p.Header); problem != "" {
			problems = append(problems, fmt.Errorf("%s: header %s", p.Name, problem))
		}
		for _, problem := range rules.CheckTrustedRanges(p.Ranges) {
			problems = append(problems, fmt.Errorf("%s: range %s", p.Name, problem))
		}
		if p.Ranges == nil {
			p.Ranges = []string{}
		}
		out.byName[p.Name] = p
	}
	if len(problems) > 0 {
		return Presets{}, fmt.Errorf("cdn presets: %w", errors.Join(problems...))
	}
	return out, nil
}
