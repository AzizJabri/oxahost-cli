package cli

import (
	"context"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AzizJabri/oxahost-cli/internal/hostbill"
	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal"
)

func (a *app) dnsCmd() *cobra.Command {
	cmd := group("dns", "DNS zones and records")
	cmd.AddCommand(
		&cobra.Command{Use: "zones", Short: "List DNS zones", Args: cobra.NoArgs, RunE: a.dnsZones},
		a.dnsListCmd(),
		&cobra.Command{Use: "types DOMAIN", Short: "Record types supported by the registrar DNS editor (User API only)",
			Args: cobra.ExactArgs(1), RunE: a.dnsTypes},
		a.dnsAddCmd(), a.dnsUpdateCmd(), a.dnsSetCmd(), a.dnsDeleteCmd(),
		a.dnsBackupCmd(), a.dnsRestoreCmd(),
	)
	return cmd
}

func (a *app) records(ctx context.Context, domain, backend string) (recordManager, error) {
	acc, err := a.login()
	if err != nil {
		return nil, err
	}
	if p, ok := acc.(*portal.Client); ok {
		if backend != "auto" {
			return nil, model.Errorf(model.ErrNotSupported, "--backend only applies to User API logins (`oxahost login --api`)")
		}
		rm, err := p.Records(ctx, domain)
		if err != nil {
			return nil, err
		}
		a.autoBackup(rm)
		return rm, nil
	}
	return acc.(*hostbill.Client).Records(ctx, domain, backend)
}

// recordFlags are the flags shared by the commands that write records.
type recordFlags struct {
	name, rtype, content, comment string
	ttl, priority                 int
	backend                       string
	yes                           bool
}

func backendFlag(cmd *cobra.Command, backend *string) {
	cmd.Flags().StringVarP(backend, "backend", "b", "auto", "[User API logins only] DNS API to use: auto, zone or domain")
}

func (f *recordFlags) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVarP(&f.rtype, "type", "t", "", "record type, e.g. A, CNAME, MX or TXT")
	fl.StringVarP(&f.name, "name", "n", "", "record name, e.g. www or @ for the apex")
	fl.StringVarP(&f.content, "content", "c", "", "record value")
	fl.IntVar(&f.ttl, "ttl", 0, "TTL in `seconds`: 600, 3600, 43200, 86400 or 172800")
	fl.IntVarP(&f.priority, "priority", "p", 0, "priority (MX and SRV)")
	fl.StringVar(&f.comment, "comment", "", "comment")
	backendFlag(cmd, &f.backend)
}

// fields returns the flags that were given.
func (f *recordFlags) fields(cmd *cobra.Command) model.Fields {
	var out model.Fields
	set := cmd.Flags().Changed
	if set("name") {
		out.Name = &f.name
	}
	if set("type") {
		out.Type = &f.rtype
	}
	if set("content") {
		out.Content = &f.content
	}
	if set("ttl") {
		out.TTL = &f.ttl
	}
	if set("priority") {
		out.Priority = &f.priority
	}
	if set("comment") {
		out.Comment = &f.comment
	}
	return out
}

func (a *app) dnsZones(cmd *cobra.Command, _ []string) error {
	acc, err := a.login()
	if err != nil {
		return err
	}
	zones, err := acc.Zones(cmd.Context())
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(zones)
	}
	rows := make([][]string, len(zones))
	for i, z := range zones {
		rows[i] = []string{strconv.Itoa(z.ZoneID), strconv.Itoa(z.ServiceID), z.Name}
	}
	a.table([]string{"ZONE_ID", "SERVICE_ID", "NAME"}, rows)
	return nil
}

func (a *app) dnsListCmd() *cobra.Command {
	var rtype, name, backend string
	var opts listOptions
	cmd := &cobra.Command{
		Use:   "list DOMAIN",
		Short: "List DNS records for a domain, grouped by type",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rm, err := a.records(cmd.Context(), args[0], backend)
			if err != nil {
				return err
			}
			var byType, byName *string
			if rtype != "" {
				byType = &rtype
			}
			if cmd.Flags().Changed("name") {
				byName = &name
			}
			recs, err := rm.List(cmd.Context(), byType, byName)
			if err != nil {
				return err
			}
			if a.json {
				return a.printJSON(recs)
			}
			a.err.println(a.err.bold(rm.Domain()) + a.err.dim("  via "+rm.Backend()))
			opts.soa = opts.soa || strings.EqualFold(rtype, "SOA")
			a.printRecords(recs, opts)
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&rtype, "type", "t", "", "only this record type")
	fl.StringVarP(&name, "name", "n", "", "only this record name (@ = apex)")
	fl.BoolVarP(&opts.wide, "wide", "w", false, "show long names and values in full")
	fl.BoolVarP(&opts.soa, "all", "a", false, "include the SOA record")
	backendFlag(cmd, &backend)
	return cmd
}

func (a *app) dnsTypes(cmd *cobra.Command, args []string) error {
	api, err := a.apiLogin(notInPortal)
	if err != nil {
		return err
	}
	types, err := api.RecordTypes(cmd.Context(), args[0])
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(types)
	}
	a.out.println(strings.Join(types, " "))
	return nil
}

func (a *app) dnsAddCmd() *cobra.Command {
	return a.dnsWriteCmd("add DOMAIN", "Add a record", "Record added.", recordManager.Add)
}

func (a *app) dnsSetCmd() *cobra.Command {
	return a.dnsWriteCmd("set DOMAIN", "Create or update the single record matching NAME + TYPE (safe to repeat; made for scripts)",
		"Record set.", recordManager.Set)
}

// dnsWriteCmd is a command that needs a name, a type and content.
func (a *app) dnsWriteCmd(use, short, done string, write func(recordManager, context.Context, model.Fields) (any, error)) *cobra.Command {
	var f recordFlags
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rm, err := a.records(cmd.Context(), args[0], f.backend)
			if err != nil {
				return err
			}
			res, err := write(rm, cmd.Context(), f.fields(cmd))
			if err != nil {
				return err
			}
			return a.printResult(res, done)
		},
	}
	f.register(cmd)
	for _, name := range []string{"type", "name", "content"} {
		cmd.MarkFlagRequired(name)
	}
	return cmd
}

func (a *app) dnsUpdateCmd() *cobra.Command {
	var f recordFlags
	cmd := &cobra.Command{
		Use:   "update DOMAIN RECORD_ID",
		Short: "Update a record; unspecified fields keep their current values",
		Long: "Update a record; unspecified fields keep their current values.\n\n" +
			"RECORD_ID is shown by `oxahost dns list`. Ids can change when the zone changes, so the record is " +
			"shown for confirmation first. For scripts, `oxahost dns set` (match by name + type) is safer.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			rm, err := a.records(cmd.Context(), args[0], f.backend)
			if err != nil {
				return err
			}
			var seen *model.Record
			if !f.yes {
				rec, err := rm.Get(cmd.Context(), args[1])
				if err != nil {
					return err
				}
				if err := a.confirm("Update %s %s -> %s (ttl %s) in %s?",
					rec.Type, rec.Name, rec.ContentString(), seconds(rec.TTL), args[0]); err != nil {
					return err
				}
				seen = &rec
			}
			res, err := rm.Update(cmd.Context(), args[1], seen, f.fields(cmd))
			if err != nil {
				return err
			}
			return a.printResult(res, "Record updated.")
		},
	}
	f.register(cmd)
	cmd.Flags().BoolVarP(&f.yes, "yes", "y", false, "skip confirmation")
	return cmd
}

func (a *app) dnsDeleteCmd() *cobra.Command {
	var yes bool
	var backend string
	cmd := &cobra.Command{
		Use:   "delete DOMAIN RECORD_ID",
		Short: "Delete a record",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			rm, err := a.records(cmd.Context(), args[0], backend)
			if err != nil {
				return err
			}
			var seen *model.Record
			if !yes {
				rec, err := rm.Get(cmd.Context(), args[1])
				if err != nil {
					return err
				}
				if err := a.confirm("Delete %s %s -> %s from %s?", rec.Type, rec.Name, rec.ContentString(), args[0]); err != nil {
					return err
				}
				seen = &rec
			}
			res, err := rm.Delete(cmd.Context(), args[1], seen)
			if err != nil {
				return err
			}
			return a.printResult(res, "Record deleted.")
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	backendFlag(cmd, &backend)
	return cmd
}
