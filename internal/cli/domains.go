package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AzizJabri/oxahost-cli/internal/hostbill"
	"github.com/AzizJabri/oxahost-cli/internal/model"
)

const notInPortal = "Not available with a browser (client-area) session yet"

func (a *app) domainsCmd() *cobra.Command {
	cmd := group("domains", "Registered domains: list, details, nameservers")
	cmd.AddCommand(
		&cobra.Command{Use: "list", Short: "List domains on the account", Args: cobra.NoArgs, RunE: a.domainsList},
		&cobra.Command{Use: "info DOMAIN", Short: "Show domain details (by name or id)", Args: cobra.ExactArgs(1), RunE: a.domainsInfo},
		&cobra.Command{Use: "ns DOMAIN", Short: "Show nameservers", Args: cobra.ExactArgs(1), RunE: a.domainsNS},
		a.domainsSetNSCmd(),
		&cobra.Command{Use: "sync DOMAIN", Short: "Re-sync status and expiry from the registrar (User API only)",
			Args: cobra.ExactArgs(1), RunE: a.domainsSync},
		&cobra.Command{Use: "check NAME", Short: "Check whether a domain is available to register; places no order (User API only)",
			Args: cobra.ExactArgs(1), RunE: a.domainsCheck},
	)
	return cmd
}

func (a *app) domainsList(cmd *cobra.Command, _ []string) error {
	acc, err := a.login()
	if err != nil {
		return err
	}
	domains, err := acc.Domains(cmd.Context())
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(domains)
	}
	rows := make([][]string, len(domains))
	for i, d := range domains {
		renew := ""
		if d.AutoRenew != nil {
			renew = map[bool]string{true: "yes", false: "no"}[*d.AutoRenew]
		}
		rows[i] = []string{strconv.Itoa(d.ID), d.Name, model.Deref(d.Status), model.Deref(d.Expires), renew}
	}
	a.table([]string{"ID", "DOMAIN", "STATUS", "EXPIRES", "AUTORENEW"}, rows)
	return nil
}

func (a *app) domainsInfo(cmd *cobra.Command, args []string) error {
	acc, err := a.login()
	if err != nil {
		return err
	}
	d, err := acc.Domain(cmd.Context(), args[0])
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(d.Details)
	}
	for _, key := range []string{"id", "name", "status", "date_created", "expires", "next_due", "autorenew", "idprotection"} {
		if d.Details.Has(key) {
			a.out.println(fmt.Sprintf("%-13s %s", key, show(d.Details.Get(key))))
		}
	}
	a.out.println(fmt.Sprintf("%-13s %s", "nameservers", strings.Join(d.Nameservers, ", ")))
	return nil
}

func (a *app) domainsNS(cmd *cobra.Command, args []string) error {
	acc, err := a.login()
	if err != nil {
		return err
	}
	var ns []string
	if api, ok := acc.(*hostbill.Client); ok {
		ns, err = api.Nameservers(cmd.Context(), args[0])
	} else {
		var d model.Domain
		d, err = acc.Domain(cmd.Context(), args[0])
		ns = d.Nameservers
	}
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(ns)
	}
	a.out.println(strings.Join(ns, "\n"))
	return nil
}

func (a *app) domainsSetNSCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "set-ns DOMAIN [NAMESERVER...]",
		Short: "Change nameservers at the registry; none = provider defaults (User API only)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Checked before asking for confirmation.
			api, err := a.apiLogin("Changing nameservers is not available with a browser session yet")
			if err != nil {
				return err
			}
			domain, ns := args[0], args[1:]
			target := strings.Join(ns, ", ")
			if target == "" {
				target = "the provider defaults"
			}
			if !yes {
				if err := a.confirm("Set nameservers of %s to %s?", domain, target); err != nil {
					return err
				}
			}
			res, err := api.SetNameservers(cmd.Context(), domain, ns)
			if err != nil {
				return err
			}
			return a.printResult(res, "Nameservers updated.")
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation")
	return cmd
}

func (a *app) domainsSync(cmd *cobra.Command, args []string) error {
	api, err := a.apiLogin(notInPortal)
	if err != nil {
		return err
	}
	res, err := api.Sync(cmd.Context(), args[0])
	if err != nil {
		return err
	}
	return a.printResult(res, "Synced.")
}

func (a *app) domainsCheck(cmd *cobra.Command, args []string) error {
	api, err := a.apiLogin(notInPortal)
	if err != nil {
		return err
	}
	res, available, err := api.Availability(cmd.Context(), args[0])
	if err != nil {
		return err
	}
	if a.json {
		return a.printJSON(res)
	}
	a.out.println(args[0] + ": " + map[bool]string{true: "available", false: "not available"}[available])
	return nil
}
