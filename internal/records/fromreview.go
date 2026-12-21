package records

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/zima-oss/jackstay/internal/cards"
	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/ids"
	"github.com/zima-oss/jackstay/internal/project"
	"github.com/zima-oss/jackstay/internal/review"
	"github.com/zima-oss/jackstay/internal/series"
)

const cardsNewUsage = "usage: jst cards new --from-review TASK ROUND --finding ID [--slug SLUG] [--json]"

func init() {
	cli.Register(cli.Command{Name: "cards new", Summary: "a card made from a review's finding", Usage: cardsNewHelp, Run: runCardsNew})
}

func runCardsNew(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	return report("cards new", cardsNew(args, stdout), stderr)
}

// fromReview is what `jst cards new` is asked.
type fromReview struct {
	task, finding, slug string
	round               int
	json                bool
}

func parseCardsNew(args []string) (fromReview, error) {
	var found fromReview
	seen := map[string]bool{}
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if seen[arg] {
			return found, project.Fail(cardsNewUsage)
		}
		seen[arg] = true
		switch arg {
		case "--json":
			found.json = true
		case "--from-review":
			if index+2 >= len(args) {
				return found, project.Fail(cardsNewUsage)
			}
			round, err := strconv.Atoi(args[index+2])
			if err != nil || round < 1 || args[index+1] == "" {
				return found, project.Fail("--from-review takes a task and a round number from 1")
			}
			found.task, found.round = args[index+1], round
			index += 2
		case "--finding", "--slug":
			if index+1 >= len(args) || args[index+1] == "" {
				return found, project.Fail(cardsNewUsage)
			}
			if arg == "--finding" {
				found.finding = args[index+1]
			} else {
				found.slug = args[index+1]
			}
			index++
		default:
			return found, project.Fail(cardsNewUsage)
		}
	}
	if found.task == "" || found.finding == "" {
		return found, project.Fail(cardsNewUsage)
	}
	if found.slug != "" && !slugPattern.MatchString(found.slug) {
		return found, project.Fail("--slug takes lowercase letters, digits and dashes (`login-after-update`)")
	}
	return found, nil
}

// cardsNew writes a card from a review's finding: the number from `cards.series`, the file from
// `cards.template`, `id` and `from_review` set in its front matter and the finding quoted after its body.
func cardsNew(args []string, stdout io.Writer) error {
	given, err := parseCardsNew(args)
	if err != nil {
		return err
	}
	proj, err := project.Here([]string{"cards", "ids", "review"})
	if err != nil {
		return project.Fail("%v", err)
	}
	section := proj.Config.Section("cards")
	if section == nil {
		return project.Fail("jackstay.json has no `cards` section")
	}
	name, _ := section["series"].(string)
	template, _ := section["template"].(string)
	var unset []string
	if name == "" {
		unset = append(unset, "`cards.series`")
	}
	if template == "" {
		unset = append(unset, "`cards.template`")
	}
	if len(unset) > 0 {
		return project.Fail("unset %s: a card from a review takes its number from `cards.series` and its file from `cards.template` (schema 6)",
			strings.Join(unset, " and "))
	}
	rules, err := cards.FromSection(section)
	if err != nil {
		return project.Fail("the `cards` section cannot be used: %v", err)
	}
	finding, err := reviewFinding(proj, given)
	if err != nil {
		return err
	}
	repo := project.Repo{Root: proj.Root}
	text, err := repo.ReadFile(template)
	if errors.Is(err, fs.ErrNotExist) {
		return project.Fail("the template %s (cards.template) is not there", template)
	}
	if err != nil {
		return project.Fail("the template %s (cards.template) cannot be read (%v)", template, err)
	}
	matter, err := series.ReadFrontMatter(string(text))
	if err != nil {
		return project.Fail("the template %s (cards.template): %v", template, err)
	}
	if !repo.IsDir(rules.Dir) {
		return project.Fail("there is no folder %s (cards.dir) in %s", rules.Dir, proj.Root)
	}
	entry, err := ids.SeriesOf(proj, name)
	if err != nil {
		return err
	}
	ctx := context.Background()
	top, _, err := ids.Highest(ctx, proj, entry)
	if err != nil {
		return err
	}
	slug := given.slug
	if slug == "" {
		slug = slugOf(finding.Title)
	}
	if next := series.Format(name, entry.Width, top+1); !rules.ID.MatchString(next) {
		return project.Fail("the next number of `ids.%s` is %s, which is no card ID of this project (they match %s); no number was handed out",
			name, next, section["id"])
	} else if file := next + "-" + slug + ".md"; rules.IDOfFile(file) != next {
		return project.Fail("%s is no card file the card readers find as %s by `cards.id` (%s); no number was handed out",
			file, next, section["id"])
	}
	handed, err := ids.Take(ctx, proj, name, 1)
	if err != nil {
		return err
	}
	identifier := handed[0]
	if !rules.ID.MatchString(identifier) {
		return project.Fail("%s is no card ID of this project (they match %s); %s is spent (a gap)", identifier, section["id"], identifier)
	}
	if file := identifier + "-" + slug + ".md"; rules.IDOfFile(file) != identifier {
		return project.Fail("%s is no card file the card readers find as %s by `cards.id` (%s); %s is spent (a gap)",
			file, identifier, section["id"], identifier)
	}
	origin := map[string]any{"task": given.task, "round": given.round, "finding": finding.ID}
	for _, item := range []struct {
		key   string
		value any
	}{{"id", identifier}, {"from_review", origin}} {
		if err := matter.Set(item.key, item.value); err != nil {
			return project.Fail("%v; %s is spent (a gap)", err, identifier)
		}
	}
	matter.Body = quoteFinding(matter.Body, given, finding)
	relative := filepath.Join(rules.Dir, identifier+"-"+slug+".md")
	place, err := repo.Path(relative)
	if err != nil {
		return project.Fail("%v; %s is spent (a gap)", err, identifier)
	}
	err = repo.Create(relative, []byte(matter.String()))
	if errors.Is(err, fs.ErrExist) {
		return project.Fail("%s exists already; %s is spent (a gap): run `jst cards new` again", place, identifier)
	}
	if err != nil {
		return project.Fail("%s cannot be written (%v); %s is spent (a gap)", place, err, identifier)
	}
	if given.json {
		encoder := json.NewEncoder(stdout)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(map[string]any{"id": identifier, "path": filepath.ToSlash(relative), "from_review": origin})
	}
	fmt.Fprintln(stdout, shownPath(place))
	return nil
}

// reviewFinding is the finding of the task's round whose id is given.finding, read from the
// project's review store.
func reviewFinding(proj project.Project, given fromReview) (review.LedgerFinding, error) {
	settings, problems := review.SettingsOf(proj.Config)
	if len(problems) > 0 {
		return review.LedgerFinding{}, project.Fail("the `review` section cannot be used: %s", strings.Join(problems, "; "))
	}
	store, err := review.StoreFor(settings, proj.Name)
	if err != nil {
		return review.LedgerFinding{}, project.Fail("%v", err)
	}
	record, err := store.ReadRound(given.task, given.round)
	if errors.Is(err, fs.ErrNotExist) {
		return review.LedgerFinding{}, project.Fail("task %q has no round %d in %s", given.task, given.round, store.Root)
	}
	if err != nil {
		return review.LedgerFinding{}, project.Fail("round %d of task %q cannot be read: %v", given.round, given.task, err)
	}
	var known []string
	for _, finding := range record.Outcome.Ledger {
		if finding.ID == given.finding {
			return finding, nil
		}
		known = append(known, finding.ID)
	}
	listed := strings.Join(known, ", ")
	if listed == "" {
		listed = "none"
	}
	return review.LedgerFinding{}, project.Fail("round %d of task %q has no finding %s (its findings: %s)", given.round, given.task, given.finding, listed)
}

// quoteFinding is body with the finding quoted after it, as the round's report gives it.
func quoteFinding(body string, given fromReview, finding review.LedgerFinding) string {
	var out strings.Builder
	out.WriteString(body)
	if body != "" && !strings.HasSuffix(body, "\n") {
		out.WriteString("\n")
	}
	if body != "" {
		out.WriteString("\n")
	}
	fmt.Fprintf(&out, "From review %s, round %d, finding %s (%s, %s, %s), at `%s`:\n\n", given.task, given.round, finding.ID,
		finding.Severity, finding.Likelihood, finding.Consequence, finding.Place)
	quoted := finding.Title + "\n\n" + strings.TrimRight(finding.Detail, "\n")
	if path := strings.TrimSpace(finding.OrdinaryPath); path != "" {
		quoted += "\n\nOrdinary-work path: " + path
	}
	for _, line := range strings.Split(strings.ReplaceAll(quoted, "\r\n", "\n"), "\n") {
		if line == "" {
			out.WriteString(">\n")
		} else {
			out.WriteString("> " + line + "\n")
		}
	}
	return out.String()
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slugOf is a file name's words made of a finding's title: lower case, runs of other characters a
// dash, at most 60 characters cut at a dash; "review-finding" when nothing is left.
func slugOf(title string) string {
	slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(slug) > 60 {
		slug = slug[:60]
		if cut := strings.LastIndex(slug, "-"); cut > 0 {
			slug = slug[:cut]
		}
		slug = strings.Trim(slug, "-")
	}
	if slug == "" {
		return "review-finding"
	}
	return slug
}
