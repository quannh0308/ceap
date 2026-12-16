package business

import (
	"context"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/registry"
)

// Model is the champion response model of a program in the group.
type Model struct {
	Name    string
	Version int
	Program string
}

type Champions interface {
	GetChampion(ctx context.Context, name string) (registry.Version, bool, error)
}

func (m Model) scoresTable() string {
	return Quote("scores_" + strings.ReplaceAll(m.Program, "-", "_"))
}

func readResponseModel(specYAML string) string {
	var s struct {
		Success string        `yaml:"success"`
		Rank    *program.Rank `yaml:"rank"`
	}
	if yaml.Unmarshal([]byte(specYAML), &s) != nil || s.Rank == nil || s.Success != "answered" {
		return ""
	}
	return s.Rank.Model
}

// FindModel returns the champion of the first program that ranks people
// for answers, the family of a review-targeting program.
func FindModel(ctx context.Context, c Champions, programs []program.Version) (*Model, error) {
	if c == nil {
		return nil, nil
	}
	for ip := range programs {
		p := &programs[ip]
		name := readResponseModel(p.SpecYAML)
		if name == "" {
			continue
		}
		v, found, err := c.GetChampion(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("read champion %s: %w", name, err)
		}
		if found && v.Program == p.ID {
			return &Model{Name: name, Version: v.Version, Program: p.ID}, nil
		}
	}
	return nil, nil
}
