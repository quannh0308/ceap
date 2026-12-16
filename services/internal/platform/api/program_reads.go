package api

import (
	"context"
	"fmt"
	"regexp"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
)

var hashedColumn = regexp.MustCompile(`\b[a-z][a-z0-9_]*` + dataset.HashSuffix + `\b`)

// checkProgramReads refuses a program that reads a dataset of another unit without a use grant, or that joins on a
// hashed personal key while such a dataset's grant does not allow joins on hashed keys. Save checks it with the
// person's reach and every run start checks it again with the reach of the program's unit, since a grant can expire.
func checkProgramReads(ctx context.Context, reach access.Reach, specYAML, gapsSQL string) error {
	b, _ := program.ParseBundle([]byte(specYAML), nil)
	hashed := hashedColumn.FindString(gapsSQL)
	fields, ids := []string{"dataset"}, []string{b.Spec.Dataset}
	for _, name := range program.JoinNames(b.Spec.Joins) {
		fields, ids = append(fields, "joins."+name), append(ids, b.Spec.Joins[name])
	}
	for i, id := range ids {
		if id == "" {
			continue
		}
		obj := access.Object{Kind: "dataset", ID: id}
		ok, err := reach.Keeps(ctx, "program_reads", obj, access.Use)
		if err != nil {
			return err
		}
		if !ok {
			return &dataset.FieldError{Field: fields[i], Reason: fmt.Sprintf("reads dataset %s of another unit without a use grant", id)}
		}
		if hashed == "" {
			continue
		}
		if ok, err = reach.Linkable(ctx, id, hashed); err != nil {
			return err
		}
		if !ok {
			return &dataset.FieldError{Field: fields[i], Reason: fmt.Sprintf("joins on the hashed key %s, and the grant on dataset %s does not allow joins on hashed keys", hashed, id)}
		}
	}
	return nil
}

// checkRunReads checks a program's reads with the reach of the unit that owns the program, before a run starts.
func (s *Server) checkRunReads(ctx context.Context, programID string, version int) error {
	v, err := s.deps.Programs.GetLatestProgram(ctx, programID)
	if version > 0 {
		v, err = s.deps.Programs.GetProgramVersion(ctx, programID, version)
	}
	if err != nil {
		return err
	}
	reach, err := s.deps.Access.ObjectReach(ctx, access.Object{Kind: "program", ID: programID})
	if err != nil {
		return err
	}
	return checkProgramReads(ctx, reach, v.SpecYAML, v.GapsSQL)
}
