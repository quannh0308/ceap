package modelrecipe

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

type Facts struct {
	Units   map[string][]string
	Columns map[string][]string
	// Words are the family's own words for its tables and columns: row nouns, column meanings and what each table is
	// about. Values are the values its columns hold most often. Fit reads both to tell a title word the data has.
	Words  []string
	Values []string
	// Finders are the finder names a migrated finder recipe's train model starts with; such a recipe runs its finder.
	Finders   []string
	Leakage   []string
	FeePolicy bool
}

type Problem struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

func (p Problem) String() string { return p.Field + ": " + p.Reason }

var (
	schedulePattern = regexp.MustCompile(`^(none|on_new_version|daily ([01]\d|2[0-3]):[0-5]\d|weekly (MON|TUE|WED|THU|FRI|SAT|SUN) ([01]\d|2[0-3]):[0-5]\d|monthly ([1-9]|1\d|2[0-8]) ([01]\d|2[0-3]):[0-5]\d)$`)
	programSchedule = regexp.MustCompile(`^((rate|cron)\([^()]{1,200}\)|manual)$`)
	shaPattern      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type checker struct {
	r        Recipe
	f        Facts
	problems []Problem
}

func (c *checker) add(field, format string, args ...any) {
	c.problems = append(c.problems, Problem{Field: field, Reason: fmt.Sprintf(format, args...)})
}

func Check(r Recipe, f Facts) []Problem {
	c := &checker{r: r, f: f}
	c.checkHead()
	c.checkUnit()
	c.checkBlocks()
	c.checkSelect()
	c.checkSend()
	c.checkArms()
	c.checkApprove()
	c.checkSchedules()
	c.checkRules()
	c.checkLeakage()
	c.checkTarget()
	c.checkInputs()
	fit, _ := Fit(r, f)
	return append(c.problems, fit...)
}

func (c *checker) checkHead() {
	r := c.r
	if r.Schema != Schema {
		c.add("schema", "must be %d", Schema)
	}
	if !recipeIDPattern.MatchString(r.RecipeID) {
		c.add("recipeId", "must be 3-80 lower-case letters, digits or dashes, starting with a letter")
	}
	if r.Family == "" || r.Table == "" {
		c.add("table", "the recipe needs its family and main table")
	}
	if c.f.Columns != nil && r.Table != "" {
		if _, ok := c.f.Columns[r.Table]; !ok {
			c.add("table", "table %s is not in the family", r.Table)
		}
	}
	c.checkPurpose()
	if r.Remedy != "" && !slices.Contains([]string{RemedyOff, RemedyPropose, RemedyAuto}, r.Remedy) {
		c.add("remedy", "must be off, propose or auto")
	}
	if r.RateLimit.PerSecond <= 0 || r.RateLimit.PerSecond > 1000 || r.RateLimit.Burst < 1 {
		c.add("rateLimit", "needs a rate above 0 and at most 1000 a second, and a burst of at least 1")
	}
}

func (c *checker) checkPurpose() {
	r := c.r
	finder := slices.Contains(Finders, r.Purpose)
	if !slices.Contains(Purposes, r.Purpose) && !finder {
		c.add("purpose", "must be one of %s", strings.Join(slices.Concat(Purposes, Finders), ", "))
	}
	if _, picks := r.Blocks[BlockSelect]; picks && finder {
		c.add("blocks.select", "a %s finder writes findings and picks nothing", r.Purpose)
	}
}

func (c *checker) checkUnit() {
	u := c.r.Unit
	if !slices.Contains(Units, u.Kind) {
		c.add("unit.kind", "must be one of %s", strings.Join(Units, ", "))
		return
	}
	if u.Kind == UnitDataset {
		if !slices.Contains(Finders, c.r.Purpose) {
			c.add("unit.kind", "a whole-dataset unit is for the anomaly and changes finders only")
		}
		return
	}
	if _, ok := c.f.Units[u.Kind]; !ok {
		c.add("unit.kind", "This data has no %s key", strings.ReplaceAll(u.Kind, "_", "-"))
	}
	if len(u.Key) == 0 {
		c.add("unit.key", "names no key column")
	}
}

func (c *checker) checkBlocks() {
	for name, b := range c.r.Blocks {
		field := "blocks." + name
		if !blockKnown(name) {
			c.add(field, "is not a block of any flow")
			continue
		}
		c.checkSource(field, name, b)
		if err := decodeBlock(name, b); err != nil {
			c.add(field+".settings", "%s", err.Error())
		}
		if b.Version < 1 {
			c.add(field+".version", "must be 1 or more")
		}
	}
}

func (c *checker) checkSource(field, name string, b Block) {
	switch {
	case !slices.Contains([]string{SourceDefault, SourcePrompt, SourceCode}, b.Source):
		c.add(field+".source", "must be default, prompt or code")
	case slices.Contains(defaultOnly, name) && b.Source != SourceDefault:
		c.add(field+".source", "the %s block runs CEAP's own code only", name)
	case c.r.Purpose == PurposeForecast && (name == BlockData || name == BlockFeatures) && b.Source == SourceCode:
		c.add(field+".source", "a forecast takes CEAP's settings only for data and features")
	case b.Source == SourceCode:
		c.checkCode(field, name, b)
	case b.App != nil && name == BlockTrain:
		c.checkTrainApp(field, b)
	case b.App != nil:
		c.add(field+".app", "only a code block names an app")
	}
}

// checkTrainApp keeps an app on CEAP's own train block to one more SageMaker candidate beside CEAP's default one.
func (c *checker) checkTrainApp(field string, b Block) {
	if b.App.App == "" || !shaPattern.MatchString(b.App.SHA256) {
		c.add(field+".app", "a train block names its app and the SHA-256 of its bundle")
	}
	if _, backend := c.r.Pins(); backend == BackendGlue {
		c.add(field+".app", "an app on the train block trains on SageMaker, so the train block may not pin the Glue backend")
	}
}

func (c *checker) checkCode(field, name string, b Block) {
	switch {
	case !slices.Contains(codeAllowed, name):
		c.add(field+".source", "the %s block takes no code", name)
	case name == BlockSend && (c.r.IsPersonUnit() || c.r.Unit.Kind == UnitOrder):
		c.add(field+".source", "a list that names people takes no code send")
	case (name == BlockScore || name == BlockSelect) && c.r.Arms.Kind == ArmsProgram:
		c.add(field+".source", "a program's arms can be worked out from public code, so it takes no code score or select")
	case b.App == nil || b.App.App == "" || !shaPattern.MatchString(b.App.SHA256):
		c.add(field+".app", "a code block names its app and the SHA-256 of its bundle")
	}
}

func blockKnown(name string) bool {
	for _, blocks := range Flows {
		if slices.Contains(blocks, name) {
			return true
		}
	}
	return false
}

func decodeBlock(name string, b Block) error {
	var err error
	switch name {
	case BlockData:
		_, err = Settings[DataSettings](b)
	case BlockFeatures:
		_, err = Settings[FeatureSettings](b)
	case BlockTarget:
		_, err = Settings[TargetSettings](b)
	case BlockTrain:
		_, err = Settings[TrainSettings](b)
	case BlockJudge:
		_, err = Settings[JudgeSettings](b)
	case BlockScore:
		_, err = Settings[ScoreSettings](b)
	case BlockFilter:
		_, err = Settings[FilterSettings](b)
	case BlockSelect:
		_, err = Settings[SelectSettings](b)
	case BlockSend:
		_, err = Settings[SendSettings](b)
	case BlockMeasure:
		_, err = Settings[MeasureSettings](b)
	default:
		_, err = Settings[map[string]any](b)
	}
	return err
}

func (c *checker) checkSelect() {
	s, err := Settings[SelectSettings](c.r.Block(BlockSelect))
	if err != nil || s.Rule == "" {
		return
	}
	switch {
	case !slices.Contains(SelectRules, s.Rule):
		c.add("blocks.select.settings.rule", "must be one of %s", strings.Join(SelectRules, ", "))
	case s.Rule == SelectPeak && !c.peakFits():
		c.add("blocks.select.settings.rule", "the peak rule needs a zone-hour forecast of both rides and speed")
	case s.Rule == SelectSegmentIn && c.r.Purpose != PurposeSegment:
		c.add("blocks.select.settings.rule", "named segments are picked by a segment recipe only")
	case s.Rule == SelectProgram && c.r.Arms.Kind != ArmsProgram:
		c.add("blocks.select.settings.rule", "the program chooser is kept only by a migrated program")
	}
	c.checkGroup(s)
	if s.N < 0 || s.N > MaxSelectN {
		c.add("blocks.select.settings.n", "must be at most %d", MaxSelectN)
	}
}

func (c *checker) checkGroup(s SelectSettings) {
	if s.Rule != SelectTopNPerGroup && s.Rule != SelectBottomNGroup {
		return
	}
	field := "blocks.select.settings.group"
	switch {
	case c.r.Unit.Kind == UnitZoneHour && s.Group != "day" && s.Group != "hour":
		c.add(field, "a zone-hour group is day or hour")
	case c.r.Unit.Kind != UnitZoneHour && c.f.Columns != nil && !slices.Contains(c.f.Columns[c.r.Table], s.Group):
		c.add(field, "the group must be a column of %s", c.r.Table)
	}
}

func (c *checker) peakFits() bool {
	t, err := Settings[TargetSettings](c.r.Block(BlockTarget))
	return err == nil && c.r.Purpose == PurposeForecast && c.r.Unit.Kind == UnitZoneHour &&
		slices.Contains(t.Measures, "rides") && slices.Contains(t.Measures, "speed")
}

func (c *checker) checkSend() {
	s, err := Settings[SendSettings](c.r.Block(BlockSend))
	if err != nil {
		return
	}
	if s.Kind != "" && !slices.Contains(SendKinds, s.Kind) {
		c.add("blocks.send.settings.kind", "must be route, handoff or list_only")
	}
	if c.r.Unit.Kind == UnitZoneHour && s.Kind == SendHandoff {
		c.add("blocks.send.settings.kind", "zone-hours go to the owner's route or stay list only")
	}
	if c.f.FeePolicy {
		return
	}
	for _, text := range sendTexts(s) {
		if program.FeeWords.MatchString(text) {
			c.add("blocks.send.settings.text", "%s", program.NoFeePolicy)
			return
		}
	}
}

func sendTexts(s SendSettings) []string {
	out := []string{s.Text}
	for _, a := range s.Actions {
		args, _ := a["arguments"].(map[string]any)
		for k, v := range args {
			if text, ok := v.(string); ok && (k == "text" || k == "message") {
				out = append(out, text)
			}
		}
	}
	return out
}

func (c *checker) checkArms() {
	a := c.r.Arms
	switch {
	case a.Kind == ArmsProgram:
		if a.Program == "" {
			c.add("arms.program", "program arms name the program they keep")
		}
	case c.r.Unit.Kind == UnitZoneHour:
		if a.Kind != ArmsPairs || a.Holdout != 0.5 {
			c.add("arms", "zone-hours use matched pairs with a holdout of 0.5")
		}
	case a.Kind != ArmsSalted:
		c.add("arms.kind", "this unit uses salted arms")
	case a.Holdout < 0.05 || a.Holdout > 0.5:
		c.add("arms.holdout", "must be from 0.05 to 0.5")
	}
}

func (c *checker) checkApprove() {
	if !slices.Contains([]string{ApproveFirstRun, ApproveEveryRun, ApproveAcceptedVersion}, c.r.Approve) {
		c.add("approve", "must be first_run, every_run or accepted_version")
	}
	s, _ := Settings[SelectSettings](c.r.Block(BlockSelect))
	if s.Rule == SelectPeak && c.r.Approve != ApproveEveryRun {
		c.add("approve", "a peak push waits for a person on every run")
	}
}

func (c *checker) checkSchedules() {
	train, _ := Settings[TrainSettings](c.r.Block(BlockTrain))
	score, _ := Settings[ScoreSettings](c.r.Block(BlockScore))
	for field, s := range map[string]string{"blocks.train.settings.schedule": train.Schedule, "blocks.score.settings.schedule": score.Schedule} {
		if s == "" || schedulePattern.MatchString(s) || (c.r.Arms.Kind == ArmsProgram && programSchedule.MatchString(s)) {
			continue
		}
		c.add(field, "must be none, on_new_version, daily HH:MM, weekly DAY HH:MM or monthly D HH:MM, in UTC")
	}
}

func (c *checker) checkRules() {
	columns := c.f.Columns[c.r.Table]
	if c.r.Purpose == PurposeForecast {
		t, _ := Settings[TargetSettings](c.r.Block(BlockTarget))
		columns = t.Measures
	}
	if columns == nil {
		return
	}
	data, _ := Settings[DataSettings](c.r.Block(BlockData))
	filter, _ := Settings[FilterSettings](c.r.Block(BlockFilter))
	rules := slices.Concat(data.Filters, filter.Rules)
	if data.Population != "" {
		rules = append(rules, NamedRule{Name: "population", Rule: data.Population})
	}
	for _, r := range rules {
		if err := check.ValidateRule(r.Rule, columns); err != nil {
			c.add("rule "+r.Name, "%s", err.Error())
		}
	}
}

func (c *checker) checkLeakage() {
	f, _ := Settings[FeatureSettings](c.r.Block(BlockFeatures))
	leak := slices.Concat(c.f.Leakage, f.Leakage)
	for _, col := range slices.Concat(f.Numbers, f.Categories, f.Amounts, f.Distinct) {
		if slices.Contains(leak, col) {
			c.add("blocks.features.settings", "leakage column %s is listed as a feature", col)
		}
	}
}

func (c *checker) checkTarget() {
	t, err := Settings[TargetSettings](c.r.Block(BlockTarget))
	if err != nil {
		return
	}
	score, _ := Settings[ScoreSettings](c.r.Block(BlockScore))
	event := t.Label == LabelRepurchase || t.Label == LabelCustom || t.Label == LabelPlan
	switch {
	case c.r.Purpose == PurposeClassify && !event && t.Label != LabelColumn:
		c.add("blocks.target.settings.label", "%s", ErrLabelShape.Error())
	case c.r.Purpose == PurposeForecast && len(t.Measures) == 0:
		c.add("blocks.target.settings.measures", "a forecast names its measures; the first is the main measure")
	case t.Label == LabelCustom && (t.Condition == "" || t.HorizonDays <= 0):
		c.add("blocks.target.settings", "a custom event label needs a condition and a horizon above 0 days")
	}
	if score.Pick != "" && (score.Pick != PickLatestOrder || !event || c.r.Unit.Kind != UnitCustomer) {
		c.add("blocks.score.settings.pick", "latest_order is the only pick, for an event label on a customer unit")
	}
	if t.Label == LabelCustom && t.Condition != "" && c.f.Columns[t.Table] != nil {
		if err := check.ValidateRule(t.Condition, c.f.Columns[t.Table]); err != nil {
			c.add("blocks.target.settings.condition", "%s", err.Error())
		}
	}
}

func (c *checker) checkInputs() {
	for i, f := range c.r.Features() {
		field := fmt.Sprintf("blocks.features.settings.inputs[%d]", i)
		if f.Column == "" {
			c.add(field+".column", "names no column")
		}
		if !slices.Contains(InputKinds, f.InputKind) {
			c.add(field+".inputKind", "must be one of %s", strings.Join(InputKinds, ", "))
		}
	}
	learner, backend := c.r.Pins()
	if learner != "" && !slices.Contains(Learners, learner) {
		c.add("blocks.train.settings.learner", "must be one of %s", strings.Join(Learners, ", "))
		return
	}
	if backend != "" && !slices.Contains(Backends, backend) {
		c.add("blocks.train.settings.backend", "must be one of %s", strings.Join(Backends, ", "))
		return
	}
	if err := RefusePin(c.r); err != nil {
		c.add("blocks.train.settings", "%s", err.Error())
	}
}
