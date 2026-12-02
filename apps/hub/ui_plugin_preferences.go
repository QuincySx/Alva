// INPUT: Compiled UI plugin IDs and one explicit enable/disable choice
// OUTPUT: Comparable disabled-plugin set persisted as an ordered JSON array
// POS: [L7 Hub product] Preserves unknown plugin choices through restarts and unrelated preference writes.
package hub

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

type UIPluginPreference struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// DisabledUIPlugins retains Preferences' value equality and encodes as a list.
type DisabledUIPlugins string

func ValidUIPluginID(id string) bool {
	prefix, slug, ok := strings.Cut(id, ".")
	return ok && (prefix == "middle" || prefix == "right" || prefix == "preview") && engineIDPattern.MatchString(slug) && len(id) <= 64
}
func (s DisabledUIPlugins) ids() []string {
	if s == "" {
		return nil
	}
	return strings.Split(string(s), ",")
}
func (s DisabledUIPlugins) Enabled(id string) bool { return !slices.Contains(s.ids(), id) }
func (s DisabledUIPlugins) validate() error {
	if len(s) > 256*65 {
		return errors.New("too many disabled UI plugins")
	}
	ids := s.ids()
	if len(ids) > 256 {
		return errors.New("too many disabled UI plugins")
	}
	for i, id := range ids {
		if !ValidUIPluginID(id) || i > 0 && id <= ids[i-1] {
			return errors.New("invalid disabled UI plugin set")
		}
	}
	return nil
}
func (s DisabledUIPlugins) change(v UIPluginPreference) (DisabledUIPlugins, error) {
	if !ValidUIPluginID(v.ID) {
		return s, errors.New("invalid UI plugin ID")
	}
	ids := s.ids()
	i, ok := slices.BinarySearch(ids, v.ID)
	if ok && v.Enabled {
		ids = slices.Delete(ids, i, i+1)
	} else if !ok && !v.Enabled {
		ids = slices.Insert(ids, i, v.ID)
	}
	next := DisabledUIPlugins(strings.Join(ids, ","))
	return next, next.validate()
}
func (s DisabledUIPlugins) MarshalJSON() ([]byte, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(s.ids())
}
func (s *DisabledUIPlugins) UnmarshalJSON(raw []byte) error {
	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil {
		return err
	}
	for _, id := range ids {
		if !ValidUIPluginID(id) {
			return errors.New("invalid disabled UI plugin ID")
		}
	}
	next := DisabledUIPlugins(strings.Join(ids, ","))
	if err := next.validate(); err != nil {
		return err
	}
	*s = next
	return nil
}
