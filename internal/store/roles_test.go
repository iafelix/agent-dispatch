package store

import (
	"errors"
	"strings"
	"testing"
)

func TestRepositoryRolesDefaultAndPersistPerStage(t *testing.T) {
	s, repo := requestStore(t)
	if repo.Roles.Design.Name != "Mimir" || repo.Roles.Code.Name != "Coder" || repo.Roles.Review.Name != "Tyr" {
		t.Fatalf("default roles = %+v", repo.Roles)
	}
	repo.Roles = RoleSettings{
		Design: AgentRole{Name: "Architect", Avatar: "mimir", Model: "design-model", Prompt: "design notes"},
		Code:   AgentRole{Name: "Builder", Avatar: "thor", Model: "code-model", Prompt: "code notes"},
		Review: AgentRole{Name: "QA", Avatar: "tyr", Model: "review-model", Prompt: "review notes"},
	}
	saved, err := s.SaveRepository(repo)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Repository(repo.ID)
	if err != nil || got.Roles != saved.Roles {
		t.Fatalf("roles = %+v, saved %+v, err %v", got.Roles, saved.Roles, err)
	}
	if got.Model != "code-model" || got.ReviewModel != "review-model" {
		t.Fatalf("legacy model defaults = %q, %q", got.Model, got.ReviewModel)
	}
}

func TestRepositoryRoleSettingsRejectInvalidInputs(t *testing.T) {
	cases := map[string]func(*RoleSettings){
		"missing display name":   func(roles *RoleSettings) { roles.Design.Name = "" },
		"oversized display name": func(roles *RoleSettings) { roles.Design.Name = strings.Repeat("x", maxRoleNameChars+1) },
		"unknown avatar":         func(roles *RoleSettings) { roles.Design.Avatar = "../../bad" },
		"oversized model":        func(roles *RoleSettings) { roles.Design.Model = strings.Repeat("x", maxRoleModelChars+1) },
		"oversized prompt":       func(roles *RoleSettings) { roles.Design.Prompt = strings.Repeat("x", maxRolePromptChars+1) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s, repo := requestStore(t)
			roles := defaultRoleSettings("", "")
			mutate(&roles)
			repo.Roles = roles
			if _, err := s.SaveRepository(repo); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("save err = %v", err)
			}
		})
	}
}

func TestLegacyRepositorySettingsReceiveDefaultRoles(t *testing.T) {
	s, repo := requestStore(t)
	if _, err := s.DB.Exec(`UPDATE repos SET config='{"id":"` + repo.ID + `","name":"example-repo","path":"/example/repo","base":"main","model":"author","review_model":"review","verify":["go","test"],"local_runs":true}'`); err != nil {
		t.Fatal(err)
	}
	got, err := s.Repository(repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Roles.Design.Model != "author" || got.Roles.Code.Model != "author" || got.Roles.Review.Model != "review" {
		t.Fatalf("migrated defaults = %+v", got.Roles)
	}
}
