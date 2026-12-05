package cli

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/petiolepro/petiole-cli/internal/api"
	"github.com/petiolepro/petiole-cli/internal/folder"
	"github.com/petiolepro/petiole-cli/internal/run"
)

// checkWorkflow is the platform's photo check, by its name: petiole check
// sends the photos to it, and petiole measure --checked reads its record.
const checkWorkflow = "photo_check"

// The objects of the check that petiole check reads, and their
// properties, as the registry names them.
const (
	readinessObject = "readiness"
	padObject       = "calibration_pad"
	verdictReady    = "ready"
)

// codeNotChecked and codeRetake: a photo petiole measure --checked does
// not send, as its check did not say it is ready.
const (
	codeNotChecked = "not_checked"
	codeRetake     = "retake"
	// codeOtherPad: the pad of a photo is not the one --pad asked for.
	codeOtherPad = "pad_not_asked"
)

// checkOptions are petiole check's flags.
type checkOptions struct {
	workflow, pad string
	sample        int
	plain, asJSON bool
}

// checking is what makes a session a check: the workflow its photos are
// checked for, the pad asked for, and the words of the check's verdicts.
type checking struct {
	// word is the workflow as it was asked for, and target that workflow
	// as the API gave it; slug is its name, as a readiness names it.
	word   string
	target api.Workflow
	slug   string
	// pad is the design --pad asked for; "" for any.
	pad string
	// sample is how many photos --sample asked for, and sampled the
	// folder's photos when a sample of them was checked.
	sample, sampled int
	// pads are the registry's pads, by their ids; nil when it could not
	// be read.
	pads     map[string]api.Pad
	registry api.Registry
}

// check sends a folder's photos to the platform's photo check, and says
// for each whether it is ready for the workflow asked, and why not; then
// how many are ready, the reasons with what to do, the pads found, and how
// the photos stand for every other workflow the check names.
func runCheck(ctx context.Context, env Env, o checkOptions, paths []string) int {
	if o.sample < 0 {
		fmt.Fprintln(env.Stderr, "petiole check: --sample is a count of photos.")
		return ExitUsage
	}
	path := "."
	if len(paths) == 1 {
		path = paths[0]
	}
	var out *lines
	if o.asJSON {
		out = newLines(env.Stdout)
		env.Stdout = env.Stderr
	}
	c := &checking{word: o.workflow, pad: o.pad, sample: o.sample}
	s, code := prepare(ctx, env, prepareOptions{name: "petiole check", path: path, workflow: checkWorkflow, checking: c})
	if s == nil {
		return code
	}
	s.lines = out
	if out != nil {
		out.checking = c
	}
	if env.Screen != nil && !o.plain && !o.asJSON && s.hasFiles() {
		return live(ctx, env, s, false)
	}
	s.printCheck()
	s.lines.check(s)
	if !s.hasFiles() {
		fmt.Fprintln(env.Stdout, "No photo here to check.")
		s.lines.done(s, run.Result{}, counts{}, folder.Summary{}, ExitFailed)
		return ExitFailed
	}

	return s.plainRun(ctx)
}

// chooseTarget takes the workflow the photos are checked for, among those
// the key may use, and the pads of the registry; the session then sends
// to the check only what both the check and that workflow take. What
// stops it is said on stderr, with its exit code.
func (c *checking) chooseTarget(ctx context.Context, s *session, name string, workflows []api.Workflow) (bool, int) {
	env := s.env
	target, found := usable(env, name, workflows, c.word)
	if !found {
		return false, ExitFailed
	}
	c.target, c.slug, c.registry = target, folder.Name(target.ID), s.registry

	registry, err := s.client.Pads(ctx)
	switch {
	case err == nil:
		rememberPads(env, s.base, registry.Pads)
		c.pads = map[string]api.Pad{}
		for _, pad := range registry.Pads {
			c.pads[pad.ID] = pad
		}
	case c.pad != "" || !api.Absent(err):
		fmt.Fprintf(env.Stderr, "%s: the pads could not be read. %s\n", name, explain(err, s.base))
		return false, ExitFailed
	}
	if c.pad != "" {
		if _, known := c.pads[c.pad]; !known {
			fmt.Fprintf(env.Stderr, "%s: --pad %s is none of the pads; petiole pads lists them.\n", name, c.pad)
			return false, ExitUsage
		}
		if takes := target.Inputs.Pad; takes != nil && !slices.Contains(takes.Designs, c.pad) {
			fmt.Fprintf(env.Stderr, "%s: %s does not take the pad %s; it takes %s.\n", name, c.slug, c.pad, strings.Join(takes.Designs, ", "))
			return false, ExitUsage
		}
	}

	// What both take: the check's types that the workflow takes too, up
	// to the smaller size; named by the workflow when they are its own.
	takes := folder.Takes{Workflow: c.slug, MaxBytes: min(s.takes.MaxBytes, target.Inputs.MaxSizeBytes)}
	for _, mime := range target.Inputs.MimeTypes {
		if slices.Contains(s.takes.Types, mime) {
			takes.Types = append(takes.Types, mime)
		}
	}
	if len(takes.Types) != len(target.Inputs.MimeTypes) || takes.MaxBytes != target.Inputs.MaxSizeBytes {
		takes.Workflow = folder.Name(s.workflow.ID) + " for " + c.slug
	}
	s.takes = takes

	return true, ExitOK
}

// head says what the check is for: the workflow and what it takes, then
// what its photos must show of a pad.
func (c *checking) head(s *session) [][2]string {
	head := [][2]string{{"Check", "for " + takesWords(c.slug, c.target.Inputs.MimeTypes, c.target.Inputs.MaxSizeBytes)}}
	var pad string
	needs := c.target.Inputs.Pad
	switch {
	case needs != nil && len(needs.Designs) == 1:
		pad = fmt.Sprintf("%s, for %s", needs.Designs[0], needsWords(needs.Needs))
	case needs != nil && len(needs.Designs) <= 4:
		pad = fmt.Sprintf("one of %d, each giving %s: %s", len(needs.Designs), needsWords(needs.Needs), strings.Join(needs.Designs, ", "))
	case needs != nil:
		pad = fmt.Sprintf("one of %d, each giving %s (petiole pads lists them)", len(needs.Designs), needsWords(needs.Needs))
	case c.target.Inputs.RequiresCalibrationPad:
		pad = "a calibration pad, in each photo"
	}
	if c.pad != "" {
		if pad != "" {
			pad += "; "
		}
		pad += "--pad asks for " + c.pad
	}
	if pad != "" {
		head = append(head, [2]string{"Pad", pad})
	}

	return head
}

// needsWords says what a workflow needs of a pad: "a scale and colours".
func needsWords(needs []string) string {
	words := make([]string, len(needs))
	for i, need := range needs {
		switch need {
		case api.PadScale:
			words[i] = "a scale"
		case api.PadColour:
			words[i] = "colours"
		default:
			words[i] = need
		}
	}
	if len(words) == 0 {
		return "nothing more"
	}

	return strings.Join(words, " and ")
}

// takeSample keeps of the folder's photos the sample asked for, spread
// evenly through them.
func (c *checking) takeSample(check *folder.Check) {
	n := len(check.Photos)
	if c.sample == 0 || c.sample >= n {
		return
	}
	c.sampled = n
	picked := make([]folder.Photo, c.sample)
	for i := range picked {
		picked[i] = check.Photos[i*n/c.sample]
	}
	check.Photos = picked
}

func (c *checking) line(objects []folder.Object) (string, bool) {
	r := c.judge(objects)
	return c.words(r), r.ready
}

func (c *checking) finish(s *session, why []folder.Left) (folder.Summary, error) {
	return folder.WriteCheckTable(s.check, s.record, why, c.columns(s), c.cells(s))
}

func (c *checking) commandWords() runWords {
	return runWords{"petiole check", "checked", "not checked"}
}

func (c *checking) ends() (string, string) {
	return verdictReady, "not " + verdictReady
}

func (c *checking) title(s *session) string {
	return folder.Name(s.workflow.ID) + " for " + c.slug
}

// readiness is what a photo's check said of one workflow: whether it said
// anything, ready or not, the reasons to retake it and the warnings.
type readiness struct {
	found             bool
	ready             bool
	reasons, warnings []string
	// otherPad is the pad of a photo that is not the one --pad asked for.
	otherPad string
}

// readinessOf is what a photo's check said of the workflow of slug.
func readinessOf(objects []folder.Object, slug string) readiness {
	for _, object := range objects {
		if object.Type == readinessObject && slices.Contains(folder.Texts(object.Properties["workflows"]), slug) {
			return readiness{
				found:    true,
				ready:    folder.Text(object.Properties["verdict"]) == verdictReady,
				reasons:  folder.Texts(object.Properties["reasons"]),
				warnings: folder.Texts(object.Properties["warnings"]),
			}
		}
	}

	return readiness{}
}

// padOf is the design of the pad a photo's check found: the colour
// reference's, which names the pad by its circles, else the pad's own,
// which names only its family, as ring-orig, until its circles are read.
// The platform reads them in that order. "" when it found none.
func padOf(objects []folder.Object) string {
	if reference, found := objectOf(objects, referenceObject); found {
		if design := folder.Text(reference.Properties["design"]); design != "" {
			return design
		}
	}
	if pad, found := objectOf(objects, padObject); found {
		return folder.Text(pad.Properties["design"])
	}

	return ""
}

// judge is what the check said of a photo for the workflow checked for,
// with the pad asked for: a photo of another is to retake.
func (c *checking) judge(objects []folder.Object) readiness {
	r := readinessOf(objects, c.slug)
	if design := padOf(objects); c.pad != "" && r.found && design != "" && design != c.pad {
		r.ready, r.otherPad = false, design
	}

	return r
}

// words say a photo's readiness in a line: "ready", or "retake" and its
// reasons in the registry's words, one verdict under another down the
// lines; its warnings after, each said a warning.
func (c *checking) words(r readiness) string {
	if !r.found {
		return "the check says nothing of " + c.slug
	}
	var each []string
	if !r.ready {
		for _, reason := range r.reasons {
			each = append(each, c.label(reason))
		}
		if r.otherPad != "" {
			each = append(each, c.otherPadWords(r.otherPad))
		}
	}
	for _, warning := range r.warnings {
		each = append(each, "warning: "+c.warning(warning))
	}
	verdict := verdictReady
	if !r.ready {
		verdict = codeRetake
	}

	return strings.TrimRight(fmt.Sprintf("%-*s  %s", len(codeRetake), verdict, strings.Join(each, "; ")), " ")
}

func (c *checking) warning(warning string) string {
	return c.registry.Words(readinessObject, "warnings", warning).Label
}

func (c *checking) label(reason string) string {
	return c.registry.Words(readinessObject, "reasons", reason).Label
}

func (c *checking) otherPadWords(design string) string {
	return fmt.Sprintf("the pad is %s, and %s was asked for", design, c.pad)
}

// columns are the table's, between its file and its end: whether each
// workflow the folder's checks name is ready and why not, then the
// properties of the check's other objects, each under its type's name.
func (c *checking) columns(s *session) []string {
	var columns []string
	for _, slug := range c.named(s) {
		columns = append(columns, "ready_"+slug, "reasons_"+slug)
	}
	for _, objectType := range c.objectTypes(s) {
		for _, property := range s.registry.Columns([]string{objectType}) {
			columns = append(columns, objectType+"_"+property)
		}
	}

	return columns
}

// cells are a checked photo's, under columns.
func (c *checking) cells(s *session) func(*folder.Entry) []string {
	named, types := c.named(s), c.objectTypes(s)
	return func(entry *folder.Entry) []string {
		var cells []string
		for _, slug := range named {
			r := readinessOf(*entry.Objects, slug)
			switch {
			case !r.found:
				cells = append(cells, "", "")
			default:
				cells = append(cells, fmt.Sprint(r.ready), strings.Join(r.reasons, ";"))
			}
		}
		for _, objectType := range types {
			var found *folder.Object
			for i, object := range *entry.Objects {
				if object.Type == objectType {
					found = &(*entry.Objects)[i]
					break
				}
			}
			for _, property := range s.registry.Columns([]string{objectType}) {
				if found == nil {
					cells = append(cells, "")
				} else {
					cells = append(cells, folder.Cell(found.Properties[property]))
				}
			}
		}
		return cells
	}
}

// named are the workflows the checks of the folder's photos name, the
// one checked for first, then the others in their order.
func (c *checking) named(s *session) []string {
	seen := map[string]bool{c.slug: true}
	var others []string
	for _, objects := range c.results(s) {
		for _, object := range objects {
			if object.Type != readinessObject {
				continue
			}
			for _, slug := range folder.Texts(object.Properties["workflows"]) {
				if !seen[slug] {
					seen[slug] = true
					others = append(others, slug)
				}
			}
		}
	}
	sort.Strings(others)

	return append([]string{c.slug}, others...)
}

// objectTypes are the check's object types but its readiness, as the
// API gives them for the check.
func (c *checking) objectTypes(s *session) []string {
	var types []string
	for _, objectType := range s.workflow.ObjectTypes {
		if objectType != readinessObject {
			types = append(types, objectType)
		}
	}

	return types
}

// results are the objects the checks of the folder's photos found, of
// each photo checked, in the folder's order.
func (c *checking) results(s *session) [][]folder.Object {
	var results [][]folder.Object
	for _, photo := range s.check.Photos {
		if entry := s.record.Photos[photo.Rel]; entry != nil && entry.Status == folder.StatusSucceeded && entry.HasResult() && entry.Objects != nil && len(*entry.Objects) > 0 {
			results = append(results, *entry.Objects)
		}
	}

	return results
}

// printEnd says what the check found: the table; how many photos are ready
// for the workflow; each reason to retake one, with how many it sends back
// and what to do; each warning; the pads found; and how the photos stand
// for every other workflow the check names. It returns 1 when a photo
// checked is not ready, or none was checked.
func (c *checking) printEnd(s *session, summary folder.Summary) int {
	w := s.env.Stdout
	row(w, "Table", near(summary.Path))
	for _, line := range c.tableLines(summary) {
		row(w, "", line)
	}
	results := c.results(s)
	if len(results) == 0 {
		fmt.Fprintln(w, "No photo was checked.")
		return ExitFailed
	}
	if c.sampled > 0 {
		row(w, "Sample", fmt.Sprintf("%d of the folder's %d photos, spread through it; petiole check without --sample checks them all", c.sample, c.sampled))
	}

	// tally counts what the photos say, each thing in the order it was
	// first said.
	type tally struct {
		n     map[string]int
		order []string
	}
	count := func(t *tally, what string) {
		if t.n == nil {
			t.n = map[string]int{}
		}
		if t.n[what] == 0 {
			t.order = append(t.order, what)
		}
		t.n[what]++
	}
	rows := func(t tally, words func(string) string) []counted {
		sort.SliceStable(t.order, func(i, j int) bool { return t.n[t.order[i]] > t.n[t.order[j]] })
		rows := make([]counted, len(t.order))
		for i, what := range t.order {
			rows[i] = counted{t.n[what], words(what)}
		}
		return rows
	}
	var why, warnings, pads tally
	ready := 0
	for _, objects := range results {
		r := c.judge(objects)
		switch {
		case r.ready:
			ready++
		case !r.found:
			count(&why, codeNotChecked)
		}
		for _, reason := range r.reasons {
			if !r.ready {
				count(&why, reason)
			}
		}
		if r.otherPad != "" {
			count(&why, codeOtherPad)
		}
		for _, warning := range r.warnings {
			count(&warnings, warning)
		}
		count(&pads, padOf(objects))
	}
	n := len(results)
	row(w, "Ready", fmt.Sprintf("%d of %d for %s", ready, n, c.slug))
	countRows(w, "Retake", rows(why, c.reasonWords))
	countRows(w, "Warnings", rows(warnings, c.warning))

	// The pads by their ids, their names beside them; the photos without
	// one last.
	none := pads.n[""]
	pads.order = slices.DeleteFunc(pads.order, func(design string) bool { return design == "" })
	width := 0
	for _, design := range pads.order {
		width = max(width, len(design))
	}
	found := rows(pads, func(design string) string {
		return strings.TrimRight(fmt.Sprintf("%-*s  %s", width, design, c.pads[design].Name), " ")
	})
	countRows(w, "Pads", append(found, counted{none, "no pad found"}))

	for i, slug := range c.named(s)[1:] {
		others := 0
		for _, objects := range results {
			if r := readinessOf(objects, slug); r.found && r.ready {
				others++
			}
		}
		label := ""
		if i == 0 {
			label = "Also"
		}
		row(w, label, fmt.Sprintf("%d of %d ready for %s", others, n, slug))
	}
	if ready < n {
		return ExitFailed
	}

	return ExitOK
}

// reasonWords say a reason to retake a photo, and what to do about it, in
// the registry's words.
func (c *checking) reasonWords(reason string) string {
	switch reason {
	case codeNotChecked:
		return "the check says nothing of " + c.slug
	case codeOtherPad:
		return "the pad is not " + c.pad + ", which --pad asked for"
	}
	words := c.registry.Words(readinessObject, "reasons", reason)
	if words.Hint == "" {
		return words.Label
	}

	return words.Label + ". " + words.Hint
}

// tableLines say what the check's table holds, under where it is: the
// photos checked, then those not, by why.
func (c *checking) tableLines(summary folder.Summary) []string {
	lines := []string{fmt.Sprintf("%d %s checked", summary.Measured, plural(summary.Measured, "photo", "photos"))}
	if summary.NotMeasured > 0 {
		lines = append(lines, fmt.Sprintf("%d not checked: %s", summary.NotMeasured, whyWords(summary.Why)))
	}

	return lines
}

// doneWords is the check's last line in the live view: how many photos
// are ready, and where the table is.
func (c *checking) doneWords(s *session, summary folder.Summary) string {
	results := c.results(s)
	ready := 0
	for _, objects := range results {
		if c.judge(objects).ready {
			ready++
		}
	}
	table := "Table: " + near(summary.Path) + "."
	switch {
	case len(results) == 0:
		return "No photo was checked. " + table
	case ready == len(results):
		return fmt.Sprintf("%d of %d ready for %s. %s", ready, len(results), c.slug, table)
	}

	return fmt.Sprintf("%d of %d ready for %s: f says why not. %s", ready, len(results), c.slug, table)
}

// keepChecked keeps of the photos to send those whose latest check said
// ready for the session's workflow; the others are not sent, with why.
// A photo not checked, or changed since its check, is not sent either.
func (s *session) keepChecked(ctx context.Context, name string, workflows []api.Workflow) bool {
	env := s.env
	var checkID string
	for _, workflow := range workflows {
		if folder.Calls(checkWorkflow, workflow.ID) {
			checkID = workflow.ID
		}
	}
	if checkID == "" {
		fmt.Fprintf(env.Stderr, "%s: --checked reads what petiole check found, and this key may not use %s. %s\n", name, checkWorkflow, checkKeyWords)
		return false
	}
	record, err := folder.LoadRecord(s.check.Root, checkID)
	if err != nil {
		fmt.Fprintf(env.Stderr, "%s: %v\n", name, err)
		return false
	}
	registry := s.registry
	if registry.ObjectTypes == nil {
		if registry, err = s.client.ObjectTypes(ctx); err != nil {
			fmt.Fprintf(env.Stderr, "%s: the registry of object types could not be read. %s\n", name, explain(err, s.base))
			return false
		}
	}
	c := &checking{slug: folder.Name(s.workflow.ID), registry: registry}
	again := "petiole check --workflow " + c.slug + " checks it"

	var kept []folder.Send
	for _, send := range s.plan.Send {
		entry := record.Photos[send.Rel]
		switch {
		case entry == nil || entry.Status != folder.StatusSucceeded || !entry.HasResult() || entry.Objects == nil:
			s.unchecked = append(s.unchecked, folder.Left{Rel: send.Rel, Code: codeNotChecked, Reason: "not checked: " + again})
			continue
		case entry.SHA256 != send.SHA256:
			s.unchecked = append(s.unchecked, folder.Left{Rel: send.Rel, Code: codeNotChecked, Reason: "changed since its check: " + again + " again"})
			continue
		}
		r := readinessOf(*entry.Objects, c.slug)
		switch {
		case !r.found:
			s.unchecked = append(s.unchecked, folder.Left{Rel: send.Rel, Code: codeNotChecked, Reason: "its check says nothing of " + c.slug})
		case !r.ready:
			labels := make([]string, len(r.reasons))
			for i, reason := range r.reasons {
				labels[i] = c.label(reason)
			}
			s.unchecked = append(s.unchecked, folder.Left{Rel: send.Rel, Code: codeRetake, Reason: "its check says to retake it: " + strings.Join(labels, "; ")})
		default:
			kept = append(kept, send)
		}
	}
	s.plan.Send = kept

	return true
}

// checkKeyWords say what to do about a key that may not use the check, and
// openKeyWords about one that may not use a workflow every organisation
// may.
var (
	checkKeyWords = "A key made before the check opened to every organisation does not name it: make one that may at " + KeysPage + "."
	openKeyWords  = "A key made before it opened to every organisation does not name it: make one that may at " + KeysPage + "."
)
