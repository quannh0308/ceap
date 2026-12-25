package modelrecipe

import "fmt"

// FinderPurposes maps each finder that a recipe can run to the recipe purpose it has.
var FinderPurposes = map[string]string{"forecast": PurposeForecast, "segments": PurposeSegment, "anomalies": PurposeAnomaly, "changes": PurposeChanges}

// FinderUnit is the unit of a finder recipe: the zone-hour when CEAP reads the table as trips between places, else
// the whole dataset.
func FinderUnit(trips bool) Unit {
	if trips {
		return Unit{Kind: UnitZoneHour, Key: []string{"place", "day", "hour"}}
	}
	return Unit{Kind: UnitDataset, Key: []string{}}
}

// FinderRecipe is a recipe that runs one finder on one table on each new data version: no score schedule, no select,
// a list only.
func FinderRecipe(dataset, finder string, unit Unit) Recipe {
	r := Recipe{Schema: Schema, RecipeID: Slug(finder + "-" + dataset), Title: fmt.Sprintf("The %s finder on %s", finder, dataset), Family: dataset,
		Table: dataset, Purpose: FinderPurposes[finder], Unit: unit, Approve: ApproveAcceptedVersion, RateLimit: RateLimit{PerSecond: 5, Burst: 10},
		Arms: Arms{Kind: ArmsSalted, Holdout: 0.1}, Blocks: map[string]Block{}}
	if unit.Kind == UnitZoneHour {
		r.Arms = Arms{Kind: ArmsPairs, Holdout: 0.5}
	}
	r.Blocks[BlockData] = defaultBlock(DataSettings{Table: dataset})
	r.Blocks[BlockTrain] = defaultBlock(TrainSettings{Schedule: ScheduleOnNewVersion, Model: finder + "@" + dataset})
	r.Blocks[BlockSend] = defaultBlock(SendSettings{Kind: SendListOnly})
	return r
}
