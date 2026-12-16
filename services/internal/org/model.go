// Package org keeps the tree of units, the roles people hold on them and the one-time move of a deployment into a root unit.
package org

import (
	"context"
	"slices"
	"strings"
	"time"
)

const (
	DefaultOrg   = "default"
	RootUnit     = "u_root"
	MaxDepth     = 8
	MaxMoveUnits = 99
	CacheTTL     = 60 * time.Second
	MaxKindLen   = 40
	MaxNameLen   = 80
)

type Role string

const (
	Viewer    Role = "viewer"
	Analyst   Role = "analyst"
	Scientist Role = "scientist"
	Approver  Role = "approver"
	Admin     Role = "admin"
)

var roleOrder = []Role{Viewer, Analyst, Scientist, Approver, Admin}

func (r Role) Rank() int { return slices.Index(roleOrder, r) + 1 }

func ParseRole(s string) (Role, bool) {
	r := Role(s)
	return r, r.Rank() > 0
}

type Right string

const (
	Read       Right = "read"
	Analyse    Right = "analyse"
	Build      Right = "build"
	Approve    Right = "approve"
	Administer Right = "administer"
)

var lowestRole = map[Right]Role{Read: Viewer, Analyse: Analyst, Build: Scientist, Approve: Approver, Administer: Admin}

// Holds says whether a role allows a right: each role holds the rights of the roles before it.
func Holds(r Role, right Right) bool {
	low, ok := lowestRole[right]
	return ok && r.Rank() >= low.Rank()
}

// LowestRole is the first role that holds a right.
func LowestRole(right Right) Role { return lowestRole[right] }

type Mode string

const (
	ModeOff Mode = "off"
	ModeLog Mode = "log"
	ModeOn  Mode = "on"
)

func ParseMode(s string) (Mode, bool) {
	m := Mode(s)
	return m, m == ModeOff || m == ModeLog || m == ModeOn
}

type Org struct {
	ID      string
	Name    string
	Root    string
	HashKey string
	Created time.Time
}

// Unit is one node of the tree. Only unit records store the path; every other record stores the unit id.
type Unit struct {
	ID       string
	Org      string
	Parent   string
	Path     []string
	Name     string
	Kind     string
	Rev      int
	Settings *Settings
}

// Settings holds what a unit sets for its subtree: the data request channel and the limits.
type Settings struct {
	Channel *Channel
	Limits  Limits
}

// Channel is the unit's data request channel, or nil when the unit sets none.
func (u Unit) Channel() *Channel {
	if u.Settings == nil {
		return nil
	}
	return u.Settings.Channel
}

// Limits are the limits the unit sets itself.
func (u Unit) Limits() Limits {
	if u.Settings == nil {
		return Limits{}
	}
	return u.Settings.Limits
}

func (u *Unit) settings() Settings {
	if u.Settings == nil {
		return Settings{}
	}
	return *u.Settings
}

func (u *Unit) SetChannel(ch *Channel) {
	s := u.settings()
	s.Channel = ch
	u.Settings = &s
}

func (u *Unit) SetLimits(l Limits) {
	s := u.settings()
	s.Limits = l
	u.Settings = &s
}

func (u Unit) Depth() int { return len(u.Path) }

// PathKey is the path as whole segments with a closing slash, so a prefix test never matches part of an id.
func (u Unit) PathKey() string { return "/" + strings.Join(u.Path, "/") + "/" }

// Covers says whether a role on u holds on unit o: o is u or below it.
func (u Unit) Covers(o Unit) bool { return strings.HasPrefix(o.PathKey(), u.PathKey()) }

type Member struct {
	Sub   string
	Unit  string
	Role  Role
	Email string
	By    string
	At    time.Time
}

type Person struct {
	Sub   string
	Email string
}

type Owner struct {
	Kind    string
	ID      string
	Unit    string
	Steward string
	At      time.Time
}

type Grant struct {
	Kind       string
	ID         string
	Unit       string
	Level      string
	Expires    time.Time
	Owner      string
	JoinHashed bool
	Warned     bool
}

type decidedKey struct{}

// WithDecided marks a call the guard allowed in mode on, so a handler's own group or list check is no longer needed.
func WithDecided(ctx context.Context) context.Context {
	return context.WithValue(ctx, decidedKey{}, true)
}

// Decided says the guard allowed this call in mode on.
func Decided(ctx context.Context) bool {
	ok, _ := ctx.Value(decidedKey{}).(bool)
	return ok
}
