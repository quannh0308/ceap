package programs

import "embed"

//go:embed */program.yaml */gaps.sql */templates/*
var Templates embed.FS
