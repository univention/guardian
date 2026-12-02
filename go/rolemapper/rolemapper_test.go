// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

package rolemapper

import (
	"slices"
	"testing"

	enginev1 "github.com/cerbos/cerbos/api/genpb/cerbos/engine/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

var mapping = Mapping{
	"my_ouadmin":   {{Name: "udm_ouadmin", HasContext: true}, {Name: "umc_ouadmin"}},
	"portal_admin": {{Name: "portal_admin"}, {Name: "umc_ouadmin"}},
}

func principal(t *testing.T, roles []string, guardianRoles []any) *enginev1.Principal {
	t.Helper()
	p := &enginev1.Principal{Id: "anna", Roles: roles}
	if guardianRoles != nil {
		list, err := structpb.NewList(guardianRoles)
		if err != nil {
			t.Fatal(err)
		}
		p.Attr = map[string]*structpb.Value{AttrGuardianRoles: structpb.NewListValue(list)}
	}
	return p
}

func TestMapPrincipal(t *testing.T) {
	tests := []struct {
		name          string
		roles         []string
		guardianRoles []any
		want          []string
	}{
		{"known role", nil, []any{"my_ouadmin"}, []string{"udm_ouadmin", "umc_ouadmin"}},
		{"context is ignored", nil, []any{"my_ouadmin&context_udm_position=ou=schule1,dc=base"}, []string{"udm_ouadmin", "umc_ouadmin"}},
		{"unknown role", nil, []any{"does_not_exist"}, nil},
		{"no guardianRoles attribute", []string{"user"}, nil, []string{"user"}},
		{"roles of the request are kept", []string{"user"}, []any{"my_ouadmin"}, []string{"user", "udm_ouadmin", "umc_ouadmin"}},
		{"no duplicates across guardianRoles", nil, []any{"my_ouadmin", "portal_admin"}, []string{"udm_ouadmin", "umc_ouadmin", "portal_admin"}},
		{"no duplicates with the request's roles", []string{"umc_ouadmin"}, []any{"my_ouadmin"}, []string{"umc_ouadmin", "udm_ouadmin"}},
		{"same role with two contexts", nil, []any{"my_ouadmin&context_udm_position=ou=schule1,dc=base", "my_ouadmin&context_udm_position=ou=schule2,dc=base"}, []string{"udm_ouadmin", "umc_ouadmin"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := principal(t, tt.roles, tt.guardianRoles)
			if err := mapping.MapPrincipal(p); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(p.GetRoles(), tt.want) {
				t.Errorf("roles = %v, want %v", p.GetRoles(), tt.want)
			}
		})
	}
}

func TestMapPrincipalRejectsMalformedAttribute(t *testing.T) {
	notAList := &enginev1.Principal{Id: "anna", Attr: map[string]*structpb.Value{AttrGuardianRoles: structpb.NewStringValue("my_ouadmin")}}
	if err := mapping.MapPrincipal(notAList); err == nil {
		t.Error("attribute that is not a list: no error")
	}
	if err := mapping.MapPrincipal(principal(t, nil, []any{"my_ouadmin", 42.0})); err == nil {
		t.Error("value that is not a string: no error")
	}
}

func TestParse(t *testing.T) {
	m, err := Parse([]byte(`{"guardianRoles": {"my_ouadmin": {"cerbosRoles": [{"name": "udm_ouadmin", "hasContext": true}, {"name": "umc_ouadmin"}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m["my_ouadmin"], mapping["my_ouadmin"]) {
		t.Errorf("mapping = %v", m)
	}

	for _, invalid := range []string{
		`not json`,
		`{"my_ouadmin": {"cerbosRoles": [{"name": "udm_ouadmin"}]}}`,
		`{"guardianRoles": {"": {"cerbosRoles": [{"name": "udm_ouadmin"}]}}}`,
		`{"guardianRoles": {"my_ouadmin&context_udm_position=ou=schule1": {"cerbosRoles": [{"name": "udm_ouadmin"}]}}}`,
		`{"guardianRoles": {"my_ouadmin": {"cerbosRoles": [{"hasContext": true}]}}}`,
	} {
		if _, err := Parse([]byte(invalid)); err == nil {
			t.Errorf("Parse(%s): no error", invalid)
		}
	}
}
