package model

// CDNPreset is one CDN provider as the operator configures it (ADR-0054): the header it writes the
// client's address in and the ranges it connects from. Management serves it (action cdnPresets);
// the control plane merges the ranges into the rule-set of each zone that names the provider.
type CDNPreset struct {
	Name   string   `json:"name"   yaml:"name"`
	Header string   `json:"header" yaml:"header"`
	Ranges []string `json:"ranges" yaml:"ranges"`
	// Source is where the provider publishes its ranges; UpdatedAt when the operator last copied
	// them. Shown to people, never read by code.
	Source    string `json:"source"    yaml:"source"`
	UpdatedAt string `json:"updatedAt" yaml:"updatedAt"`
}

// CDNPresetLookup finds a provider's preset by name.
type CDNPresetLookup interface {
	CDNPreset(name string) (CDNPreset, bool)
}
