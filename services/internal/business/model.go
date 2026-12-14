package business

import (
	"context"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/quannh0308/ceap/services/internal/model"
	"github.com/quannh0308/ceap/services/internal/program"
)

// Model is the champion response model of a program in the group.
type Model struct {
	Name    string
	Version int
	Program string
}

type Champions interface {
	GetChampion(ctx context.Context, name string) (model.Version, bool, error)
}

func (m Model) scoresTable() string {
	return quote("scores_" + strings.ReplaceAll(m.Program, "-", "_"))
}

func readRankModel(specYAML string) string {
	var s struct {
		Rank *program.Rank `yaml:"rank"`
	}
	if yaml.Unmarshal([]byte(specYAML), &s) != nil || s.Rank == nil {
		return ""
	}
	return s.Rank.Model
}

func FindModel(ctx context.Context, c Champions, programs []program.Version, g Group) (*Model, error) {
	if c == nil {
		return nil, nil
	}
	for ip := range programs {
		p := &programs[ip]
		name := readRankModel(p.SpecYAML)
		if name == "" || g.Table(p.DatasetID).Dataset == "" {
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
