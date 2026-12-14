// Tests of the member roles, grants and workspace names.

package core

import "testing"

func TestRoles(t *testing.T) {
	for _, role := range []string{RoleOwner, RoleAdmin, RoleMember, RoleViewer} {
		if !ValidRole(role) {
			t.Errorf("%s must be a role", role)
		}
	}
	if ValidRole("") || ValidRole("root") {
		t.Error("an unknown role passed")
	}
	if LimitedRole(RoleOwner) || LimitedRole(RoleAdmin) || !LimitedRole(RoleMember) || !LimitedRole(RoleViewer) {
		t.Error("LimitedRole: owners and admins reach every repository")
	}
}

func TestMayManage(t *testing.T) {
	for _, tc := range []struct {
		by    string
		roles []string
		code  Code
	}{
		{RoleOwner, []string{RoleOwner, RoleAdmin}, ""},
		{RoleAdmin, []string{RoleMember, RoleViewer}, ""},
		{RoleAdmin, nil, ""},
		{RoleAdmin, []string{RoleMember, RoleOwner}, Forbidden},
		{RoleMember, []string{RoleViewer}, Forbidden},
		{RoleViewer, nil, Forbidden},
		{"", nil, Forbidden},
	} {
		if err := MayManage(tc.by, tc.roles...); CodeOf(err) != tc.code {
			t.Errorf("%s managing %v: err = %v, want code %q", tc.by, tc.roles, err, tc.code)
		}
	}
}

func TestCheckGrantee(t *testing.T) {
	for _, tc := range []struct {
		kind, subject string
		code          Code
	}{
		{GrantMember, "42", ""},
		{GrantToken, "7", ""},
		{"team", "42", Invalid},
		{GrantMember, "", Invalid},
		{GrantMember, "4 2", Invalid},
		{GrantMember, "1' OR '1'='1", Invalid},
	} {
		if err := CheckGrantee(tc.kind, tc.subject); CodeOf(err) != tc.code {
			t.Errorf("%s %q: err = %v, want code %q", tc.kind, tc.subject, err, tc.code)
		}
	}
}

func TestNames(t *testing.T) {
	for slug, want := range map[string]bool{"abc": true, "team-1": true, "ab": false, "1ab": false, "Team": false, "a_b": false,
		"a123456789012345678901234567890123456789": true, "a1234567890123456789012345678901234567890": false} {
		if ValidSlug(slug) != want {
			t.Errorf("ValidSlug(%q) != %v", slug, want)
		}
	}
	for name, want := range map[string]bool{"ab": true, "pro-2": true, "a": false, "2x": false, "Pro": false} {
		if ValidPlanName(name) != want {
			t.Errorf("ValidPlanName(%q) != %v", name, want)
		}
	}
}
