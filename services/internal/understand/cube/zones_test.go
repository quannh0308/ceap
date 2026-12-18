package cube

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"
)

// square is a closed ring of five points.
func square(x, y, side float64) ring {
	return ring{{x, y}, {x, y + side}, {x + side, y + side}, {x + side, y}, {x, y}}
}

// shpOf writes a .shp file of polygons, each a list of rings.
func shpOf(shapes ...[]ring) []byte {
	var b bytes.Buffer
	b.Write(make([]byte, shpHeader))
	for i, rings := range shapes {
		var rec bytes.Buffer
		points := 0
		for _, r := range rings {
			points += len(r)
		}
		_ = binary.Write(&rec, binary.LittleEndian, uint32(shpPolygon))
		rec.Write(make([]byte, 32))
		_ = binary.Write(&rec, binary.LittleEndian, uint32(len(rings)))
		_ = binary.Write(&rec, binary.LittleEndian, uint32(points))
		at := 0
		for _, r := range rings {
			_ = binary.Write(&rec, binary.LittleEndian, uint32(at))
			at += len(r)
		}
		for _, r := range rings {
			for _, p := range r {
				_ = binary.Write(&rec, binary.LittleEndian, math.Float64bits(p[0]))
				_ = binary.Write(&rec, binary.LittleEndian, math.Float64bits(p[1]))
			}
		}
		_ = binary.Write(&b, binary.BigEndian, uint32(i+1))
		_ = binary.Write(&b, binary.BigEndian, uint32(rec.Len()/2))
		b.Write(rec.Bytes())
	}
	return b.Bytes()
}

func one(r ring) []ring { return []ring{r} }

// dbfOf writes a dBase file with a zone name field and a LocationID number field.
func dbfOf(ids []string) []byte {
	fields := []struct {
		name  string
		width int
	}{{"zone", 8}, {"LocationID", 6}}
	header := dbfFieldSize + dbfFieldSize*len(fields) + 1
	size := 1 + 8 + 6
	b := make([]byte, header)
	b[0] = 3
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(ids)))
	binary.LittleEndian.PutUint16(b[8:10], uint16(header))
	binary.LittleEndian.PutUint16(b[10:12], uint16(size))
	for i, f := range fields {
		p := dbfFieldSize * (i + 1)
		copy(b[p:p+11], f.name)
		b[p+11] = 'C'
		b[p+16] = byte(f.width)
	}
	b[header-1] = 0x0D
	for _, id := range ids {
		b = append(b, ' ')
		b = append(b, fmt.Sprintf("%-8s%6s", "z"+id, id+".0")...)
	}
	return b
}

func zipOf(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestZonesThatShareABorderTouchAndZonesAcrossTheWaterDoNot(t *testing.T) {
	shapes := shpOf(one(square(1e6, 2e5, 1000)), one(square(1e6+1000, 2e5, 1000)), one(square(1e6+1500, 2e5+1000, 500)), one(square(1e6+5000, 2e5, 1000)), one(square(1e6+1000.5, 2e5, 999)))
	ids := []string{"1", "2", "3", "4", "2"}
	pairs, zones, err := ZonePairs(zipOf(t, map[string][]byte{"taxi_zones/taxi_zones.shp": shapes, "taxi_zones/taxi_zones.dbf": dbfOf(ids), "x.prj": []byte("x")}), "LocationID")
	if err != nil {
		t.Fatal(err)
	}
	if zones != 4 {
		t.Fatalf("zones %d", zones)
	}
	want := [][2]string{{"1", "2"}, {"2", "3"}}
	if !slices.Equal(pairs, want) {
		t.Fatalf("pairs %v, want %v", pairs, want)
	}
}

func TestABorderWithFewVerticesOnOneSideStillTouchesAndTwoIslandsOfOneZoneDoNotBridge(t *testing.T) {
	long := ring{{0, 0}, {0, 3000}, {1000, 3000}, {1000, 0}, {0, 0}}
	notch := ring{{1000, 1400}, {1000, 1600}, {1200, 1600}, {1200, 1400}, {1000, 1400}}
	islands := []ring{square(5000, 0, 100), square(5000, 2900, 100)}
	shp := shpOf(one(long), one(notch), islands, one(square(2000, 1400, 100)))
	pairs, _, err := ZonePairs(zipOf(t, map[string][]byte{"z.shp": shp, "z.dbf": dbfOf([]string{"1", "2", "3", "4"})}), "LocationID")
	if err != nil || !slices.Equal(pairs, [][2]string{{"1", "2"}}) {
		t.Fatalf("pairs %v err %v", pairs, err)
	}
}

func TestAPolygonFileInDegreesTouchesOnlyWithinMetres(t *testing.T) {
	shp := shpOf(one(square(-74, 40.7, 0.01)), one(square(-73.99, 40.7, 0.01)), one(square(-73.97, 40.7, 0.01)))
	pairs, _, err := ZonePairs(zipOf(t, map[string][]byte{"z.shp": shp, "z.dbf": dbfOf([]string{"7", "8", "9"})}), "locationid")
	if err != nil || !slices.Equal(pairs, [][2]string{{"7", "8"}}) {
		t.Fatalf("pairs %v err %v", pairs, err)
	}
}

func TestAZipWithNoPolygonsIsRefused(t *testing.T) {
	for _, z := range [][]byte{[]byte("not a zip"), zipOf(t, map[string][]byte{"a.csv": []byte("x")})} {
		if _, _, err := ZonePairs(z, "LocationID"); !errors.Is(err, ErrNotZones) {
			t.Fatalf("err %v", err)
		}
	}
	z := zipOf(t, map[string][]byte{"z.shp": shpOf(one(square(0, 0, 1))), "z.dbf": dbfOf([]string{"1"})})
	if _, _, err := ZonePairs(z, "OBJECTID"); !errors.Is(err, ErrNotZones) {
		t.Fatalf("a missing id field: %v", err)
	}
}
