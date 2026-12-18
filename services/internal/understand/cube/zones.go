package cube

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
)

const (
	// TouchFeet is how close two zone borders must come to count as touching, in the polygon file's feet: a shared
	// border, never a river.
	TouchFeet = 10
	// TouchDegrees is the same reach for a file in longitude and latitude, about 3 metres.
	TouchDegrees = 0.00003
	shpHeader    = 100
	shpPolygon   = 5
	maxZipBytes  = 20 << 20
	dbfFieldSize = 32
)

// ErrNotZones is a polygon file CEAP cannot read as zones.
var ErrNotZones = errors.New("the file holds no zone polygons CEAP can read")

// ZonePairs reads a zipped polygon file (.shp with its .dbf) and returns each pair of zones whose borders touch, by
// the id field, and how many zones it holds.
func ZonePairs(zipped []byte, idField string) (pairs [][2]string, zones int, err error) {
	shp, dbf, err := zoneFiles(zipped)
	if err != nil {
		return nil, 0, err
	}
	ids, err := dbfColumn(dbf, idField)
	if err != nil {
		return nil, 0, err
	}
	shapes, err := shpPoints(shp)
	if err != nil {
		return nil, 0, err
	}
	if len(shapes) != len(ids) {
		return nil, 0, fmt.Errorf("%w: %d polygons and %d ids", ErrNotZones, len(shapes), len(ids))
	}
	return touching(ids, shapes), countDistinct(ids), nil
}

func zoneFiles(zipped []byte) (shp, dbf []byte, err error) {
	if len(zipped) > maxZipBytes {
		return nil, nil, fmt.Errorf("%w: the zip passes %d bytes", ErrNotZones, maxZipBytes)
	}
	r, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrNotZones, err)
	}
	for _, f := range r.File {
		switch strings.ToLower(path.Ext(f.Name)) {
		case ".shp":
			shp, err = readZipped(f)
		case ".dbf":
			dbf, err = readZipped(f)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	if shp == nil || dbf == nil {
		return nil, nil, fmt.Errorf("%w: no .shp and .dbf in the zip", ErrNotZones)
	}
	return shp, dbf, nil
}

func readZipped(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", f.Name, err)
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(io.LimitReader(rc, 4*maxZipBytes))
}

// dbfColumn reads one text or number field of every record of a dBase file, in record order.
func dbfColumn(b []byte, name string) ([]string, error) {
	if len(b) < dbfFieldSize {
		return nil, fmt.Errorf("%w: the .dbf is too short", ErrNotZones)
	}
	records := int(binary.LittleEndian.Uint32(b[4:8]))
	header := int(binary.LittleEndian.Uint16(b[8:10]))
	size := int(binary.LittleEndian.Uint16(b[10:12]))
	offset, width := -1, 0
	at := 1
	for p := dbfFieldSize; p+dbfFieldSize <= len(b) && b[p] != 0x0D; p += dbfFieldSize {
		field := strings.TrimRight(string(b[p:p+11]), "\x00 ")
		w := int(b[p+16])
		if strings.EqualFold(field, name) {
			offset, width = at, w
		}
		at += w
	}
	if offset < 0 {
		return nil, fmt.Errorf("%w: no field %s in the .dbf", ErrNotZones, name)
	}
	out := make([]string, 0, records)
	for i := range records {
		start := header + i*size
		if start+size > len(b) {
			return nil, fmt.Errorf("%w: the .dbf ends inside record %d", ErrNotZones, i)
		}
		v := strings.TrimSpace(string(b[start+offset : start+offset+width]))
		if f, err := strconv.ParseFloat(v, 64); err == nil && f == math.Trunc(f) {
			v = strconv.FormatInt(int64(f), 10)
		}
		out = append(out, v)
	}
	return out, nil
}

// ring is one closed ring of a polygon.
type ring [][2]float64

// shpPoints reads the rings of every polygon record of a .shp file, in record order.
func shpPoints(b []byte) ([][]ring, error) {
	var out [][]ring
	for p := shpHeader; p+8 <= len(b); {
		length := int(binary.BigEndian.Uint32(b[p+4:p+8])) * 2
		body := p + 8
		if body+length > len(b) || length < 4 {
			return nil, fmt.Errorf("%w: a .shp record runs past the file", ErrNotZones)
		}
		rec := b[body : body+length]
		if t := binary.LittleEndian.Uint32(rec[0:4]); t != shpPolygon {
			return nil, fmt.Errorf("%w: shape type %d is not a polygon", ErrNotZones, t)
		}
		if len(rec) < 44 {
			return nil, fmt.Errorf("%w: a polygon record is too short", ErrNotZones)
		}
		parts := int(binary.LittleEndian.Uint32(rec[36:40]))
		points := int(binary.LittleEndian.Uint32(rec[40:44]))
		start := 44 + 4*parts
		if start+16*points > len(rec) {
			return nil, fmt.Errorf("%w: a polygon holds fewer points than it says", ErrNotZones)
		}
		pts := make([][2]float64, points)
		for i := range points {
			q := start + 16*i
			pts[i] = [2]float64{math.Float64frombits(binary.LittleEndian.Uint64(rec[q : q+8])), math.Float64frombits(binary.LittleEndian.Uint64(rec[q+8 : q+16]))}
		}
		out = append(out, splitRings(rec[44:start], pts))
		p = body + length
	}
	return out, nil
}

// splitRings cuts a record's points at its part starts.
func splitRings(parts []byte, pts [][2]float64) []ring {
	starts := make([]int, 0, len(parts)/4+1)
	for i := 0; i+4 <= len(parts); i += 4 {
		if s := int(binary.LittleEndian.Uint32(parts[i : i+4])); s >= 0 && s < len(pts) {
			starts = append(starts, s)
		}
	}
	starts = append(starts, len(pts))
	out := make([]ring, 0, len(starts))
	for i := 0; i+1 < len(starts); i++ {
		if starts[i] < starts[i+1] {
			out = append(out, pts[starts[i]:starts[i+1]])
		}
	}
	return out
}

// dense adds a point every step along each edge of a ring, so a border with few vertices on one side still meets
// the vertices of the zone on the other side.
func dense(r ring, step float64) ring {
	out := make(ring, 0, len(r))
	for i := range r {
		out = append(out, r[i])
		if i+1 == len(r) {
			break
		}
		dx, dy := r[i+1][0]-r[i][0], r[i+1][1]-r[i][1]
		n := int(math.Hypot(dx, dy) / step)
		for k := 1; k < n; k++ {
			f := float64(k) / float64(n)
			out = append(out, [2]float64{r[i][0] + f*dx, r[i][1] + f*dy})
		}
	}
	return out
}

// touching snaps every vertex to a grid of TouchFeet and pairs the zones that hold vertices in the same or a
// neighbouring cell.
func touching(ids []string, shapes [][]ring) [][2]string {
	at := gridCells(ids, shapes)
	seen := map[[2]string]bool{}
	for c, here := range at {
		for _, d := range neighbourhood {
			for _, b := range at[cell{c.x + d[0], c.y + d[1]}] {
				pairUp(seen, here, b)
			}
		}
	}
	out := make([][2]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b [2]string) int {
		if c := strings.Compare(a[0], b[0]); c != 0 {
			return c
		}
		return strings.Compare(a[1], b[1])
	})
	return out
}

// cell is one square of the touch grid.
type cell struct{ x, y int64 }

// neighbourhood is a cell and the eight around it.
var neighbourhood = [9][2]int64{{-1, -1}, {-1, 0}, {-1, 1}, {0, -1}, {0, 0}, {0, 1}, {1, -1}, {1, 0}, {1, 1}}

// gridCells lists the zones that hold a vertex in each cell, after the edges are densified.
func gridCells(ids []string, shapes [][]ring) map[cell][]string {
	size := gridSize(shapes)
	at := map[cell][]string{}
	for i, rings := range shapes {
		for _, r := range rings {
			for _, pt := range dense(r, size) {
				c := cell{int64(math.Floor(pt[0] / size)), int64(math.Floor(pt[1] / size))}
				if !slices.Contains(at[c], ids[i]) {
					at[c] = append(at[c], ids[i])
				}
			}
		}
	}
	return at
}

func pairUp(seen map[[2]string]bool, here []string, b string) {
	for _, a := range here {
		if a != b {
			seen[orderedPair(a, b)] = true
		}
	}
}

// gridSize is TouchFeet for a projected file, or TouchDegrees when every vertex reads as a longitude and latitude.
func gridSize(shapes [][]ring) float64 {
	for _, rings := range shapes {
		for _, r := range rings {
			for _, pt := range r {
				if math.Abs(pt[0]) > 180 || math.Abs(pt[1]) > 90 {
					return TouchFeet
				}
			}
		}
	}
	return TouchDegrees
}

func orderedPair(a, b string) [2]string {
	if numberLess(b, a) {
		a, b = b, a
	}
	return [2]string{a, b}
}

func numberLess(a, b string) bool {
	x, errA := strconv.Atoi(a)
	y, errB := strconv.Atoi(b)
	if errA == nil && errB == nil {
		return x < y
	}
	return a < b
}

func countDistinct(ids []string) int {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return len(set)
}
