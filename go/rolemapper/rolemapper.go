// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

// Package rolemapper maps the guardianRoles of a Cerbos principal to Cerbos roles.
package rolemapper

import (
	"encoding/json"
	"fmt"
	"strings"

	enginev1 "github.com/cerbos/cerbos/api/genpb/cerbos/engine/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// AttrGuardianRoles is the principal attribute that carries the guardianRoles of the user.
const AttrGuardianRoles = "guardianRoles"

// contextSeparator separates the name of a guardianRole from its context,
// as in "my_ouadmin&context_udm_position=ou=schule1,dc=base".
const contextSeparator = "&"

// Mapping maps the name of a guardianRole to the Cerbos roles it bundles.
type Mapping map[string][]CerbosRole

// CerbosRole is one Cerbos role of a guardianRole.
type CerbosRole struct {
	Name string `json:"name"`
	// HasContext says whether the role takes the context of a guardianRoles value. Unused until guardian#302.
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

// MapPrincipal adds the Cerbos roles of each known guardianRole of the principal to its roles.
// It ignores unknown guardianRoles and the context; guardian#302 defines the real rules.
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
	seen := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		seen[role] = struct{}{}
	}

	for _, item := range list.GetValues() {
		s, ok := item.GetKind().(*structpb.Value_StringValue)
		if !ok {
			return fmt.Errorf("attribute %s contains a value that is not a string", AttrGuardianRoles)
		}
		name, _, _ := strings.Cut(s.StringValue, contextSeparator)
		for _, role := range m[name] {
			if _, dup := seen[role.Name]; dup {
				continue
			}
			seen[role.Name] = struct{}{}
			roles = append(roles, role.Name)
		}
	}

	p.Roles = roles
	return nil
}
