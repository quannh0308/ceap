package program

import (
	"io/fs"
	"path"
	"strings"

	"github.com/quannh0308/ceap/apps"
)

type catalogTemplates struct{}

func (catalogTemplates) Open(name string) (fs.File, error) {
	first, rest, _ := strings.Cut(name, "/")
	return apps.Catalog.Open(path.Join(first, "template", rest))
}
