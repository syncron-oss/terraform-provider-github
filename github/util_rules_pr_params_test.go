package github

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/google/go-github/v93/github"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

// as asserts v to T and fails the test otherwise.
func as[T any](t *testing.T, v any) T {
	t.Helper()
	out, ok := v.(T)
	if !ok {
		t.Fatalf("expected %T, got %T", out, v)
	}
	return out
}

func actorSet(actors ...map[string]any) *schema.Set {
	items := make([]any, 0, len(actors))
	for _, a := range actors {
		items = append(items, a)
	}
	return schema.NewSet(func(v any) int {
		m, _ := v.(map[string]any)
		id, _ := m["id"].(int)
		return id
	}, items)
}

func pullRequestRules(overrides map[string]any) []any {
	pr := map[string]any{
		"dismiss_stale_reviews_on_push":                   true,
		"require_code_owner_review":                       true,
		"require_last_push_approval":                      true,
		"required_approving_review_count":                 1,
		"required_review_thread_resolution":               true,
		"allowed_merge_methods":                           []any{"squash"},
		"require_extra_approval_for_unattributed_changes": true,
		"dismissal_restriction":                           []any{},
	}
	maps.Copy(pr, overrides)
	return []any{map[string]any{"pull_request": []any{pr}}}
}

func marshalRules(t *testing.T, rules *github.RepositoryRulesetRules) string {
	t.Helper()
	b, err := json.Marshal(rules)
	if err != nil {
		t.Fatalf("marshal rules: %v", err)
	}
	return string(b)
}

func TestPullRequestDismissalRestrictionRoundTrip(t *testing.T) {
	t.Parallel()

	input := pullRequestRules(map[string]any{
		"dismissal_restriction": []any{map[string]any{
			"allowed_actor": actorSet(
				map[string]any{"id": 128075593, "type": "User"},
				map[string]any{"id": 42, "type": "Team"},
			),
		}},
	})

	expanded := expandRules(input, false)
	restriction := expanded.PullRequest.DismissalRestriction
	if restriction == nil || !restriction.Enabled {
		t.Fatalf("expected an enabled dismissal restriction, got %+v", restriction)
	}
	if len(restriction.AllowedActors) != 2 {
		t.Fatalf("expected 2 allowed actors, got %d", len(restriction.AllowedActors))
	}
	if body := marshalRules(t, expanded); !strings.Contains(body, `"dismissal_restriction":{"allowed_actors":[`) ||
		!strings.Contains(body, `"enabled":true`) {
		t.Errorf("dismissal restriction missing from request body: %s", body)
	}

	flattened := as[map[string]any](t, flattenRules(t.Context(), expanded, false)[0])
	pr := as[[]map[string]any](t, flattened["pull_request"])[0]
	block := as[[]map[string]any](t, pr["dismissal_restriction"])
	if len(block) != 1 {
		t.Fatalf("expected 1 dismissal_restriction block, got %d", len(block))
	}
	actors := as[[]map[string]any](t, block[0]["allowed_actor"])
	got := map[int]string{}
	for _, a := range actors {
		got[as[int](t, a["id"])] = as[string](t, a["type"])
	}
	if got[128075593] != "User" || got[42] != "Team" || len(got) != 2 {
		t.Errorf("unexpected actors after round trip: %v", got)
	}
}

func TestPullRequestNoDismissalRestrictionIsSentDisabled(t *testing.T) {
	t.Parallel()

	expanded := expandRules(pullRequestRules(nil), false)
	restriction := expanded.PullRequest.DismissalRestriction
	if restriction == nil || restriction.Enabled {
		t.Fatalf("expected an explicit disabled restriction so updates clear it, got %+v", restriction)
	}

	flattened := as[map[string]any](t, flattenRules(t.Context(), expanded, false)[0])
	pr := as[[]map[string]any](t, flattened["pull_request"])[0]
	if block := as[[]map[string]any](t, pr["dismissal_restriction"]); len(block) != 0 {
		t.Errorf("expected no dismissal_restriction block, got %v", block)
	}
}

func TestPullRequestEmptyDismissalRestrictionAllowsNobody(t *testing.T) {
	t.Parallel()

	input := pullRequestRules(map[string]any{"dismissal_restriction": []any{nil}})
	restriction := expandRules(input, false).PullRequest.DismissalRestriction
	if restriction == nil || !restriction.Enabled || len(restriction.AllowedActors) != 0 {
		t.Fatalf("expected an enabled restriction without actors, got %+v", restriction)
	}
}

func TestPullRequestUnattributedChangesRoundTrip(t *testing.T) {
	t.Parallel()

	for _, want := range []bool{true, false} {
		input := pullRequestRules(map[string]any{"require_extra_approval_for_unattributed_changes": want})
		expanded := expandRules(input, false)
		if expanded.PullRequest.RequireExtraApprovalForUnattributedChanges != want {
			t.Errorf("expand: expected %v, got %v", want, expanded.PullRequest.RequireExtraApprovalForUnattributedChanges)
		}
		body := marshalRules(t, expanded)
		if wantJSON := `"require_extra_approval_for_unattributed_changes":` + map[bool]string{true: "true", false: "false"}[want]; !strings.Contains(body, wantJSON) {
			t.Errorf("expected %s in request body: %s", wantJSON, body)
		}
		flattened := as[map[string]any](t, flattenRules(t.Context(), expanded, false)[0])
		pr := as[[]map[string]any](t, flattened["pull_request"])[0]
		if pr["require_extra_approval_for_unattributed_changes"] != want {
			t.Errorf("flatten: expected %v, got %v", want, pr["require_extra_approval_for_unattributed_changes"])
		}
	}
}

func TestRequiredStatusChecksEmptyList(t *testing.T) {
	t.Parallel()

	input := []any{map[string]any{"required_status_checks": []any{map[string]any{
		"required_check":                       schema.NewSet(schema.HashString, nil),
		"strict_required_status_checks_policy": true,
		"do_not_enforce_on_create":             false,
	}}}}

	expanded := expandRules(input, false)
	checks := expanded.RequiredStatusChecks
	if checks == nil || checks.RequiredStatusChecks == nil || len(checks.RequiredStatusChecks) != 0 {
		t.Fatalf("expected a non-nil empty check list, got %+v", checks)
	}
	if !checks.StrictRequiredStatusChecksPolicy {
		t.Error("expected strict policy to be kept")
	}
	if body := marshalRules(t, expanded); !strings.Contains(body, `"required_status_checks":[]`) {
		t.Errorf("expected an empty JSON array (not null) for required_status_checks: %s", body)
	}

	flattened := as[map[string]any](t, flattenRules(t.Context(), expanded, false)[0])
	block := as[[]map[string]any](t, flattened["required_status_checks"])[0]
	if got := as[[]map[string]any](t, block["required_check"]); len(got) != 0 {
		t.Errorf("expected no required_check after round trip, got %v", got)
	}
	if block["strict_required_status_checks_policy"] != true {
		t.Error("expected strict policy after round trip")
	}
}

func TestRequiredStatusChecksEmptyBlock(t *testing.T) {
	t.Parallel()

	expanded := expandRules([]any{map[string]any{"required_status_checks": []any{nil}}}, false)
	if expanded.RequiredStatusChecks == nil || len(expanded.RequiredStatusChecks.RequiredStatusChecks) != 0 {
		t.Fatalf("expected an empty status checks rule, got %+v", expanded.RequiredStatusChecks)
	}
}

func TestRulesetSchemasAllowNewPullRequestParameters(t *testing.T) {
	t.Parallel()

	for name, resource := range map[string]*schema.Resource{
		"repository":   resourceGithubRepositoryRuleset(),
		"organization": resourceGithubOrganizationRuleset(),
	} {
		if err := resource.InternalValidate(nil, true); err != nil {
			t.Fatalf("%s ruleset schema invalid: %v", name, err)
		}
		rules := as[*schema.Resource](t, resource.Schema["rules"].Elem).Schema
		pr := as[*schema.Resource](t, rules["pull_request"].Elem).Schema
		if s := pr["require_extra_approval_for_unattributed_changes"]; s == nil || s.Default != true {
			t.Errorf("%s: require_extra_approval_for_unattributed_changes must default to true", name)
		}
		if pr["dismissal_restriction"] == nil {
			t.Errorf("%s: dismissal_restriction missing", name)
		}
		check := as[*schema.Resource](t, rules["required_status_checks"].Elem).Schema["required_check"]
		if check.Required || check.MinItems != 0 {
			t.Errorf("%s: required_check must allow an empty list", name)
		}
	}
}
