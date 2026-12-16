package org

import "math"

// Figures are the numbers of one unit that a rollup adds up.
type Figures struct {
	Members      int
	Datasets     int
	Rows         int
	Models       int
	Attention    int
	MemosWaiting int
	SpendUSD     float64
}

// Add sums two sets of figures; spend keeps whole cents.
func (f Figures) Add(o Figures) Figures {
	return Figures{Members: f.Members + o.Members, Datasets: f.Datasets + o.Datasets, Rows: f.Rows + o.Rows, Models: f.Models + o.Models,
		Attention: f.Attention + o.Attention, MemosWaiting: f.MemosWaiting + o.MemosWaiting, SpendUSD: cents(f.SpendUSD + o.SpendUSD)}
}

func cents(v float64) float64 { return math.Round(v*100) / 100 }

// Rollup gives each unit of a subtree its own figures plus the rollups of its child units.
func Rollup(t Tree, top string, own map[string]Figures) map[string]Figures {
	out := map[string]Figures{}
	rollInto(t, top, own, out)
	return out
}

func rollInto(t Tree, id string, own, out map[string]Figures) Figures {
	sum := own[id]
	for _, c := range t.Children(id) {
		sum = sum.Add(rollInto(t, c.ID, own, out))
	}
	out[id] = sum
	return sum
}

// OwnSpend is the spend of each unit less the spend of its child units. A spend item already adds every unit below
// it, so the rollup of the own parts gives each spend item back.
func OwnSpend(t Tree, items map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(items))
	for id, v := range items {
		for _, c := range t.Children(id) {
			v -= items[c.ID]
		}
		out[id] = cents(v)
	}
	return out
}
