// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

// Package rolemapper maps the guardianRoles of a Cerbos principal to Cerbos roles.
package rolemapper

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	enginev1 "github.com/cerbos/cerbos/api/genpb/cerbos/engine/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// AttrGuardianRoles is the principal attribute that carries the guardianRoles of the user.
const AttrGuardianRoles = "guardianRoles"

// AttrContextRoles is the principal attribute that MapPrincipal fills with the Cerbos roles
// that take a context, one entry per role and context, as in {"role": "udm_ouadmin", "position": "ou=schule1,dc=base"}.
const AttrContextRoles = "context_roles"

// contextSeparator separates the name of a guardianRole from its context,
// as in "my_ouadmin&context_udm_position=ou=schule1,dc=base".
const contextSeparator = "&"

// Mapping maps the name of a guardianRole to the Cerbos roles it bundles.
type Mapping map[string][]CerbosRole

// CerbosRole is one Cerbos role of a guardianRole.
type CerbosRole struct {
	Name string `json:"name"`
	// HasContext says whether the role takes the context of a guardianRoles value, see AttrContextRoles.
	HasContext bool `json:"hasContext,omitempty"`
}

// document is the JSON form of a mapping:
//
//	{"guardianRoles": {"my_ouadmin": {"cerbosRoles": [{"name": "udm_ouadmin", "hasContext": true}]}}}
type document struct {
	GuardianRoles map[string]struct {
		CerbosRoles []CerbosRole `json:"cerbosRoles"`
	} `json:"guardianRoles"`
}

// Parse reads a mapping from JSON, see document.
func Parse(data []byte) (Mapping, error) {
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing role mapping: %w", err)
	}
	if doc.GuardianRoles == nil {
		return nil, fmt.Errorf("role mapping has no guardianRoles")
	}

	m := make(Mapping, len(doc.GuardianRoles))
	for name, guardianRole := range doc.GuardianRoles {
		if name == "" || strings.Contains(name, contextSeparator) {
			return nil, fmt.Errorf("invalid guardianRole name %q", name)
		}
		for _, role := range guardianRole.CerbosRoles {
			if role.Name == "" {
				return nil, fmt.Errorf("guardianRole %q has a Cerbos role without a name", name)
			}
		}
		m[name] = guardianRole.CerbosRoles
	}
	return m, nil
}

// MapPrincipal adds the Cerbos roles of each known guardianRole of the principal to its roles,
// and writes the context of each value to AttrContextRoles for the Cerbos roles with HasContext.
// It ignores unknown guardianRoles, unless the principal ends up without any role.
// An error means the principal can't be mapped, and the request must not be evaluated.
func (m Mapping) MapPrincipal(p *enginev1.Principal) error {
	value, ok := p.GetAttr()[AttrGuardianRoles]
	if !ok {
		return nil
	}
	list := value.GetListValue()
	if list == nil {
		return fmt.Errorf("attribute %s is not a list", AttrGuardianRoles)
	}

	roles := p.GetRoles()
	// Cerbos rejects a principal with duplicate roles.
	seenRoles := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		seenRoles[role] = struct{}{}
	}
	var contextRoles []*structpb.Value
	type contextRole struct{ role, context string }
	seenContextRoles := map[contextRole]struct{}{}
	var names []string

	for _, item := range list.GetValues() {
		s, ok := item.GetKind().(*structpb.Value_StringValue)
		if !ok {
			return fmt.Errorf("attribute %s contains a value that is not a string", AttrGuardianRoles)
		}
		name, context := parseGuardianRole(s.StringValue)
		names = append(names, name)
		joinedContext := strings.Join(context, contextSeparator)
		for _, role := range m[name] {
			if _, dup := seenRoles[role.Name]; !dup {
				seenRoles[role.Name] = struct{}{}
				roles = append(roles, role.Name)
			}
			if !role.HasContext || len(context) == 0 {
				continue
			}
			key := contextRole{role.Name, joinedContext}
			if _, dup := seenContextRoles[key]; dup {
				continue
			}
			seenContextRoles[key] = struct{}{}
			fields := make(map[string]*structpb.Value, len(context)+1)
			fields["role"] = structpb.NewStringValue(role.Name)
			for _, kv := range context {
				k, v, _ := strings.Cut(kv, "=")
				fields[k] = structpb.NewStringValue(v)
			}
			contextRoles = append(contextRoles, structpb.NewStructValue(&structpb.Struct{Fields: fields}))
		}
	}

	// Cerbos would reject the principal with "principal.roles: value is required", which hides the cause.
	if len(roles) == 0 {
		return fmt.Errorf("none of the guardianRoles %v is in the mapping", names)
	}

	p.Roles = roles
	// The mapper owns AttrContextRoles: a client must not bring its own contexts.
	delete(p.Attr, AttrContextRoles)
	if len(contextRoles) > 0 {
		p.Attr[AttrContextRoles] = structpb.NewListValue(&structpb.ListValue{Values: contextRoles})
	}
	return nil
}

// parseGuardianRole splits a guardianRoles value like
// "my_ouadmin&udm:contexts:position=ou=schule1,dc=base" into its name and its context,
// sorted "key=value" pairs. Parts without "=" are skipped.
// Assumption: the syntax is the one guardian#302 proposes, and #302 hasn't confirmed it.
func parseGuardianRole(value string) (name string, context []string) {
	name, rest, _ := strings.Cut(value, contextSeparator)
	if rest == "" {
		return name, nil
	}
	for part := range strings.SplitSeq(rest, contextSeparator) {
		key, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if key, ok = contextKey(key); ok {
			context = append(context, key+"="+v)
		}
	}
	slices.Sort(context)
	return name, context
}

// contextKey returns the key under which a context goes into an AttrContextRoles entry,
// or false if the context must be skipped.
// Assumption: this copies _normalize_actor_roles in UDM, whose policies read the short key,
// so "udm:contexts:position" becomes "position".
func contextKey(key string) (string, bool) {
	if i := strings.LastIndex(key, ":"); i >= 0 {
		key = key[i+1:]
	}
	// "role" names the Cerbos role of the entry; a context must not replace it.
	return key, key != "role"
}
