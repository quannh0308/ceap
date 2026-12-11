package apps

import "embed"

//go:embed */app.yaml */template/program.yaml */template/*.sql */template/templates/*
var Catalog embed.FS
