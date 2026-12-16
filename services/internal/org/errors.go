package org

import (
	"errors"
	"fmt"
)

var (
	ErrNotSetUp     = errors.New("this stage has no organization yet: run orgmove first")
	ErrNotFound     = errors.New("not found")
	ErrNameTaken    = errors.New("name taken")
	ErrNotEmpty     = errors.New("unit is not empty")
	ErrTooDeep      = errors.New("too deep")
	ErrMoveTooLarge = errors.New("move too large")
	ErrConflict     = errors.New("the tree changed during the call; read it again")
	ErrLastAdmin    = errors.New("the organization must keep at least one admin")
	ErrNoPerson     = errors.New("no signed-in person")
	ErrExists       = errors.New("record exists")
)

// FieldError names the request field that is not valid.
type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string { return e.Field + " " + e.Reason }

// ForbiddenError is a refusal inside reach: it names the right and the unit where the right is needed.
type ForbiddenError struct {
	Need     Right
	Unit     string
	UnitName string
}

func (e *ForbiddenError) Error() string {
	return fmt.Sprintf("needs %s on %s", e.Need, e.UnitName)
}
