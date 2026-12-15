package store

import (
	"fmt"
	"strings"
)

const (
	maxRoleNameChars   = 80
	maxRoleModelChars  = 200
	maxRolePromptChars = 4000
)

var validRoleAvatars = map[string]bool{
	"": true, "odin": true, "freya": true, "mimir": true, "thor": true, "loki": true,
	"tyr": true, "saga": true, "brokkr": true, "heimdall": true, "fenrir": true,
}

// AgentRole configures the display and prompt for one existing workflow stage.
// The stage's tools and permissions remain controlled by Go.
type AgentRole struct {
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
}

// RoleSettings configures the design, code, and review stages.
type RoleSettings struct {
	Design AgentRole `json:"design"`
	Code   AgentRole `json:"code"`
	Review AgentRole `json:"review"`
}

func defaultRoleSettings(model, reviewModel string) RoleSettings {
	return RoleSettings{
		Design: AgentRole{Name: "Mimir", Avatar: "mimir", Model: model},
		Code:   AgentRole{Name: "Coder", Model: model},
		Review: AgentRole{Name: "Tyr", Avatar: "tyr", Model: reviewModel},
	}
}

func normalizeRepositoryRoles(repo Repository) Repository {
	if repo.Roles == (RoleSettings{}) {
		repo.Roles = defaultRoleSettings(repo.Model, repo.ReviewModel)
	}
	repo.Roles.Design = trimAgentRole(repo.Roles.Design)
	repo.Roles.Code = trimAgentRole(repo.Roles.Code)
	repo.Roles.Review = trimAgentRole(repo.Roles.Review)
	return repo
}

func trimAgentRole(role AgentRole) AgentRole {
	role.Name = strings.TrimSpace(role.Name)
	role.Avatar = strings.TrimSpace(role.Avatar)
	role.Model = strings.TrimSpace(role.Model)
	role.Prompt = strings.TrimSpace(role.Prompt)
	return role
}

func validateRoleSettings(roles RoleSettings) error {
	for stage, role := range map[string]AgentRole{
		"design": roles.Design,
		"code":   roles.Code,
		"review": roles.Review,
	} {
		if role.Name == "" || len(role.Name) > maxRoleNameChars {
			return fmt.Errorf("%w: %s role name must be 1 to %d characters", ErrInvalidInput, stage, maxRoleNameChars)
		}
		if len(role.Model) > maxRoleModelChars {
			return fmt.Errorf("%w: %s role model exceeds %d characters", ErrInvalidInput, stage, maxRoleModelChars)
		}
		if len(role.Prompt) > maxRolePromptChars {
			return fmt.Errorf("%w: %s role prompt exceeds %d characters", ErrInvalidInput, stage, maxRolePromptChars)
		}
		if !validRoleAvatars[role.Avatar] {
			return fmt.Errorf("%w: %s role avatar is not available", ErrInvalidInput, stage)
		}
	}
	return nil
}
