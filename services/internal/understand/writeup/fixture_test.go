package writeup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	Family string `json:"family"`
	Name   string `json:"name"`
	Tables []struct {
		Name    string `json:"name"`
		Rows    int64  `json:"rows"`
		Version int    `json:"version"`
	} `json:"tables"`
	Home struct {
		Numbers struct {
			Tables []struct {
				Dataset, Noun, From, To string
			} `json:"tables"`
		} `json:"numbers"`
	} `json:"home"`
	Story struct {
		Dataset    string      `json:"dataset"`
		Statements []Statement `json:"statements"`
	} `json:"story"`
	Asked struct {
		Shape       string   `json:"shape"`
		Role        string   `json:"role"`
		Goals       []string `json:"goals"`
		Cannot      []string `json:"cannot"`
		Enrichments []struct {
			Status string `json:"status"`
			Source struct {
				ID string `json:"id"`
			} `json:"source"`
		} `json:"enrichments"`
		Asked []struct {
			ID        string             `json:"id"`
			Answer    string             `json:"answer"`
			Metric    string             `json:"metric"`
			Strength  string             `json:"strength"`
			Readiness string             `json:"readiness"`
			Rank      int                `json:"rank"`
			Numbers   map[string]float64 `json:"numbers"`
			Formula   string             `json:"formula"`
		} `json:"asked"`
	} `json:"asked"`
	Findings struct {
		Items []struct {
			Finding
			Judge struct {
				Passed bool `json:"passed"`
			} `json:"judge"`
		} `json:"items"`
		Skipped []Skip `json:"skipped"`
	} `json:"findings"`
	Practices []struct {
		Practice   string          `json:"practice"`
		Data       string          `json:"data"`
		Setter     string          `json:"setter"`
		SetterName string          `json:"setterName"`
		Checks     []PracticeCheck `json:"checks"`
	} `json:"practices"`
	Proposals struct {
		Business []Action `json:"business"`
	} `json:"proposals"`
	Built struct {
		Tables []struct {
			Table string `json:"table"`
			Bytes int64  `json:"bytes"`
		} `json:"tables"`
	} `json:"built"`
	Runs []struct {
		Flow      string     `json:"flow"`
		Title     string     `json:"title"`
		Triggers  []string   `json:"triggers"`
		Services  []string   `json:"services"`
		Last      time.Time  `json:"last"`
		Next      *time.Time `json:"next"`
		LastState string     `json:"lastState"`
		Cost      *struct {
			PerRunUSD float64 `json:"perRunUsd"`
		} `json:"cost"`
	} `json:"runs"`
	Cost struct {
		Glue14d map[string]struct {
			USD float64 `json:"usd"`
		} `json:"glue14d"`
	} `json:"cost"`
}

var outsideNouns = map[string]string{"weather_central_park": "weather", "taxi_zone_neighbours": "zone neighbours", "taxi_zones": "zones",
	"fhv_trips": "for-hire trips", "us_holidays": "holidays"}

// domains are the domain step's results the six proof families are expected to get (lane D writes them on dev).
var domains = map[string]Domain{
	"nyc_yellow":  {ID: "city_taxi", State: DomainPicked, Title: "city taxi trips", Place: "New York", From: []string{"zone names", "fare columns"}},
	"fin_account": {ID: DomainOther, State: DomainOther, From: []string{"account and amount columns"}},
}

var counts = map[string][]Count{
	"nyc_yellow":        {{Kind: "finder", Words: "model finders", N: 4}, {Kind: "model", Words: "tip models", N: 1}, {Kind: "knowledge", Words: "knowledge entries", N: 87}, {Kind: "answers", Words: "answers you asked for", N: 215, History: true}},
	"card_history":      {{Kind: "finder", Words: "model finders", N: 4}, {Kind: "model", Words: "fraud models", N: 1}, {Kind: "knowledge", Words: "knowledge entries", N: 22}},
	"paysim_full":       {{Kind: "finder", Words: "model finders", N: 1}, {Kind: "model", Words: "fraud models", N: 1}, {Kind: "knowledge", Words: "knowledge entries", N: 33}},
	"telco_subscribers": {{Kind: "finder", Words: "model finders", N: 3}, {Kind: "knowledge", Words: "knowledge entries", N: 54}},
	"fin_account":       {{Kind: "finder", Words: "model finders", N: 3}, {Kind: "knowledge", Words: "knowledge entries", N: 65}},
	"hdfs_1b":           {{Kind: "finder", Words: "model finders", N: 2}, {Kind: "knowledge", Words: "knowledge entries", N: 24}},
}

var quietDay = map[string]float64{"nyc_yellow": 0.52, "card_history": 0.004, "paysim_full": 0.04, "telco_subscribers": 0.003, "fin_account": 0.002, "hdfs_1b": 0.07}

// peakPricing is the playbook's peak pricing practice as lane D writes it for city_taxi.
var peakPricing = Practice{ID: "peak_pricing", Title: "Peak pricing", Lever: "set_price",
	Source: &Source{URL: "https://www.uber.com/us/en/drive/driver-app/how-surge-works/", Title: "Uber", Read: "2026-12-19",
		Quote: "prices may increase to help ensure that those who need a ride can get one"}}

var checkAnswers = map[string]string{"peak_charge": "peak_fee_extra", "past_price_change": "change_fare_per_mile_2012-09"}

func loadFixture(t testing.TB, family string) (Inputs, Built, Runs, Cost) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", family+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	in := Inputs{Family: f.Family, Name: f.Name, Shape: f.Asked.Shape, Role: f.Asked.Role, Goals: f.Asked.Goals, Cannot: f.Asked.Cannot,
		StoryTable: f.Story.Dataset, Story: f.Story.Statements, Skipped: f.Findings.Skipped, Actions: f.Proposals.Business, Domain: domainOf(family)}
	in.Tables = fixtureTables(&f)
	fixtureFacts(&f, &in)
	return in, fixtureBuilt(&f), fixtureRuns(&f), fixtureCost(&f)
}

func domainOf(family string) Domain {
	if d, ok := domains[family]; ok {
		return d
	}
	return Domain{State: DomainUnrecognised}
}

func fixtureTables(f *fixture) []Table {
	var out []Table
	for _, t := range f.Tables {
		tb := Table{Name: t.Name, Rows: t.Rows, Version: t.Version, Columns: profiles[t.Name], Key: entityKeys[t.Name]}
		for _, h := range f.Home.Numbers.Tables {
			if h.Dataset == t.Name {
				tb.Noun, tb.From, tb.To = h.Noun, h.From, h.To
			}
		}
		out = append(out, tb)
	}
	return out
}

func fixtureFacts(f *fixture, in *Inputs) {
	for _, e := range f.Asked.Enrichments {
		if e.Status == "loaded" {
			in.Outside = append(in.Outside, Outside{Noun: outsideNouns[e.Source.ID]})
		}
	}
	for _, a := range f.Asked.Asked {
		in.Asked = append(in.Asked, Answer{ID: a.ID, Text: a.Answer, Metric: a.Metric, Strength: a.Strength, Readiness: a.Readiness,
			Rank: a.Rank, Numbers: a.Numbers, Formula: a.Formula})
	}
	for _, x := range f.Findings.Items {
		fd := x.Finding
		fd.Passed = x.Judge.Passed
		in.Findings = append(in.Findings, fd)
	}
	for _, p := range f.Practices {
		pr := Practice{ID: p.Practice, Data: p.Data, Setter: p.Setter, SetterName: p.SetterName, Checks: p.Checks}
		if p.Practice == peakPricing.ID {
			pr.Title, pr.Lever, pr.Source = peakPricing.Title, peakPricing.Lever, peakPricing.Source
		}
		for i := range pr.Checks {
			pr.Checks[i].Answer = checkAnswers[pr.Checks[i].ID]
		}
		in.Practices = append(in.Practices, pr)
	}
}

func fixtureBuilt(f *fixture) Built {
	b := Built{Family: f.Family, ReadAt: time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC), Counts: counts[f.Family]}
	for _, t := range f.Built.Tables {
		b.Items = append(b.Items, BuiltItem{Purpose: t.Table, Store: storeTables, Bytes: t.Bytes, Engineer: t.Table})
	}
	return b
}

func fixtureRuns(f *fixture) Runs {
	r := Runs{Family: f.Family, ReadAt: time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)}
	for i := range f.Runs {
		x := &f.Runs[i]
		if len(x.Triggers) == 0 || strings.Contains(strings.ToLower(x.Triggers[0]), "press") {
			continue
		}
		it := RunItem{Flow: x.Flow, Title: x.Title, Trigger: strings.ToLower(x.Triggers[0][:1]) + x.Triggers[0][1:], Services: x.Services, Last: x.Last, LastState: x.LastState}
		if x.Next != nil {
			it.Next = *x.Next
		}
		if x.Cost != nil {
			it.PerRunUSD = x.Cost.PerRunUSD
		}
		r.Items = append(r.Items, it)
	}
	return r
}

func fixtureCost(f *fixture) Cost {
	total := 0.0
	for _, j := range f.Cost.Glue14d {
		total += j.USD
	}
	return Cost{QuietDayUSD: quietDay[f.Family], Avg14USD: total / 14, ByService: map[string]float64{"glue": total}, Accuracy: map[string]string{"glue": AccuracyRough},
		NotCounted: []string{"Lambda", "Step Functions", "DynamoDB", "CloudWatch", "data transfer"}, Source: SourceJobRuns}
}
