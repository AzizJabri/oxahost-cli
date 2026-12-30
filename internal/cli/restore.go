package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/AzizJabri/oxahost-cli/internal/backup"
	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal"
)

// autoBackup makes rm save the zone before the first change it makes. A failure is
// only a warning: the user asked for the change, not for the backup.
func (a *app) autoBackup(rm *portal.Records) {
	rm.BeforeWrite = func(recs []model.Record) {
		name, err := backup.SaveAuto(rm.Domain(), recs)
		if err != nil {
			a.err.println(a.err.yellow("Warning: the zone could not be backed up before this change: " + err.Error()))
			return
		}
		a.err.println(a.err.dim("Backup of the zone before this change: " + name))
	}
}

// zoneFor returns the records of a domain for commands that need the client area.
func (a *app) zoneFor(cmd *cobra.Command, domain string) (*portal.Records, error) {
	rm, err := a.records(cmd.Context(), domain, "auto")
	if err != nil {
		return nil, err
	}
	if p, ok := rm.(*portal.Records); ok {
		return p, nil
	}
	return nil, model.Errorf(model.ErrNotSupported, "Backups need a browser login (`oxahost login`)")
}

func (a *app) dnsBackupCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "backup DOMAIN",
		Short: "Save all DNS records of a domain to a file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rm, err := a.zoneFor(cmd, args[0])
			if err != nil {
				return err
			}
			recs, err := rm.List(cmd.Context(), nil, nil)
			if err != nil {
				return err
			}
			f, err := backup.New(rm.Domain(), recs)
			if err != nil {
				return err
			}
			if output == "-" {
				data, err := f.JSON()
				a.out.print(string(data))
				return err
			}
			if output == "" {
				output = f.Domain + "-" + f.CreatedAt.Local().Format("20060102-150405") + ".json"
			}
			if err := f.Create(output); err != nil {
				return err
			}
			if a.json {
				return a.printJSON(struct {
					Domain  string `json:"domain"`
					File    string `json:"file"`
					Records int    `json:"records"`
				}{f.Domain, output, len(f.Records)})
			}
			a.out.println(a.out.green(fmt.Sprintf("Saved %s of %s to %s", count(len(f.Records), "record"), f.Domain, output)))
			return nil
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "`file` to write, or - for stdout (default DOMAIN-DATE-TIME.json); never replaces a file")
	return cmd
}

func (a *app) dnsRestoreCmd() *cobra.Command {
	var yes, dryRun, exact bool
	cmd := &cobra.Command{
		Use:   "restore DOMAIN [FILE]",
		Short: "Put DNS records back as they were in a backup",
		Long: "Put DNS records back as they were in a backup. Without FILE, list the automatic backups.\n\n" +
			"Missing records are added and changed ones get their old value back, after showing the changes and asking. " +
			"Records that are not in the backup are kept, unless --exact is given. " +
			"The SOA record and the domain's own NS records are never changed.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return a.listBackups(args[0])
			}
			rm, err := a.zoneFor(cmd, args[0])
			if err != nil {
				return err
			}
			f, err := backup.Load(rm.Domain(), args[1])
			if err != nil {
				return err
			}
			plan, err := rm.PlanRestore(cmd.Context(), f.Models(), exact)
			if err != nil {
				return err
			}
			if a.json {
				a.printPlan(a.err, f, plan)
			} else {
				a.printPlan(a.out, f, plan)
			}
			applied := 0
			if len(plan.Changes) > 0 && !dryRun {
				if !yes {
					if err := a.confirm("Make %s to %s?", count(len(plan.Changes), "change"), f.Domain); err != nil {
						return err
					}
				}
				applied, err = rm.Restore(cmd.Context(), plan, func(c portal.Change) {
					a.err.println(a.err.dim("Done: " + a.err.describe(c)))
				})
				if err != nil {
					return fmt.Errorf("%d of %s made, then it stopped: %w\nRun the same command again to do the rest",
						applied, count(len(plan.Changes), "change"), err)
				}
			}
			if a.json {
				if err := a.printJSON(planJSON(f, plan, applied)); err != nil {
					return err
				}
			} else if applied > 0 {
				a.out.println(a.out.green("Restored: " + count(applied, "change") + " made."))
			}
			if n := len(plan.Skipped); n > 0 && !dryRun {
				return fmt.Errorf("%s of the backup could not be put back, see above", count(n, "record"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "only show what would change")
	cmd.Flags().BoolVar(&exact, "exact", false, "also delete records that are not in the backup")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	return cmd
}

func (a *app) listBackups(domain string) error {
	list, err := backup.ListAuto(domain)
	if err != nil {
		return err
	}
	if a.json {
		type entry struct {
			Name      string    `json:"name"`
			CreatedAt time.Time `json:"created_at"`
			Records   int       `json:"records"`
			Path      string    `json:"path"`
		}
		out := make([]entry, len(list))
		for i, b := range list {
			out[i] = entry{b.Name, b.CreatedAt, len(b.Records), b.Path}
		}
		return a.printJSON(out)
	}
	if len(list) == 0 {
		a.out.println("No automatic backups of " + domain + " yet. One is made before each change.")
		return nil
	}
	rows := make([][]string, len(list))
	for i, b := range list {
		rows[i] = []string{b.Name, b.CreatedAt.Local().Format("2006-01-02 15:04:05"), strconv.Itoa(len(b.Records))}
	}
	a.table([]string{"BACKUP", "SAVED", "RECORDS"}, rows)
	a.err.println(a.err.dim("\nTo see what restoring one would do: oxahost dns restore " + domain + " BACKUP --dry-run"))
	return nil
}

func (a *app) printPlan(p *printer, f *backup.File, plan *portal.Plan) {
	when := f.CreatedAt.Local().Format("2006-01-02 15:04:05")
	if len(plan.Changes) == 0 {
		p.println("Nothing to restore: " + f.Domain + " has everything in the backup of " + when + ".")
	} else {
		p.println(p.bold(f.Domain) + p.dim("  back to "+when))
	}
	for _, c := range plan.Changes {
		p.println("  " + p.describe(c))
	}
	for _, s := range plan.Skipped {
		p.println(p.yellow(fmt.Sprintf("  ! skip    %s %s %s: %s", s.Record.Type, s.Record.Name, s.Record.ContentString(), s.Reason)))
	}
	if n := len(plan.Kept); n > 0 {
		p.println(p.dim("Not in the backup, kept (--exact deletes them): " + count(n, "record")))
		for _, r := range plan.Kept {
			p.println(p.dim("  = " + r.Type + " " + r.Name + " " + r.ContentString()))
		}
	}
}

// describe is one line about a change.
func (p *printer) describe(c portal.Change) string {
	r, out := c.To, ""
	switch c.Action {
	case portal.ActionAdd:
		out = p.green("+ add   ")
	case portal.ActionDelete:
		r, out = c.From, p.red("- delete")
	default:
		out = p.yellow("~ change")
	}
	out += " " + r.Type + " " + r.Name + " "
	if c.Action != portal.ActionChange {
		return out + strings.TrimSpace(r.ContentString()+"  "+details(*r)) + note(c)
	}
	var parts []string
	if old, now := c.From.ContentString(), c.To.ContentString(); old != now {
		parts = append(parts, old+" -> "+now)
	} else {
		parts = append(parts, now)
	}
	if old, now := details(*c.From), details(*c.To); old != now {
		parts = append(parts, old+" -> "+now)
	}
	return out + strings.Join(parts, "  ") + note(c)
}

func details(r model.Record) string {
	s := "(ttl " + seconds(r.TTL)
	if r.Priority != nil {
		s += ", priority " + strconv.Itoa(*r.Priority)
	}
	if c := model.Deref(r.Comment); c != "" {
		s += ", comment " + strconv.Quote(c)
	}
	return s + ")"
}

func note(c portal.Change) string {
	if c.Note == "" {
		return ""
	}
	return "  [" + c.Note + "]"
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return strconv.Itoa(n) + " " + what
}

func planJSON(f *backup.File, plan *portal.Plan, applied int) any {
	type change struct {
		Action string         `json:"action"`
		From   *backup.Record `json:"from"`
		To     *backup.Record `json:"to"`
		Note   string         `json:"note,omitempty"`
	}
	type skipped struct {
		Record backup.Record `json:"record"`
		Reason string        `json:"reason"`
	}
	record := func(r *model.Record) *backup.Record {
		if r == nil {
			return nil
		}
		return model.Ptr(backup.FromModel(*r))
	}
	out := struct {
		Domain    string          `json:"domain"`
		CreatedAt time.Time       `json:"backup_created_at"`
		Changes   []change        `json:"changes"`
		Applied   int             `json:"applied"`
		Skipped   []skipped       `json:"skipped"`
		Kept      []backup.Record `json:"kept"`
	}{f.Domain, f.CreatedAt, []change{}, applied, []skipped{}, []backup.Record{}}
	for _, c := range plan.Changes {
		out.Changes = append(out.Changes, change{c.Action, record(c.From), record(c.To), c.Note})
	}
	for _, s := range plan.Skipped {
		out.Skipped = append(out.Skipped, skipped{backup.FromModel(s.Record), s.Reason})
	}
	for _, r := range plan.Kept {
		out.Kept = append(out.Kept, backup.FromModel(r))
	}
	return out
}
