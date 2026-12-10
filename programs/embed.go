package programs

import "embed"

//go:embed */program.yaml */*.sql */templates/*
var Templates embed.FS
