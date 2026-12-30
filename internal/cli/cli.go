// Package cli implements the oxahost command line.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AzizJabri/oxahost-cli/internal/browser"
	"github.com/AzizJabri/oxahost-cli/internal/hostbill"
	"github.com/AzizJabri/oxahost-cli/internal/model"
	"github.com/AzizJabri/oxahost-cli/internal/portal"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

// Version is the program's version. Releases set it with -ldflags -X; otherwise
// it comes from the build information that `go install` leaves.
var Version string

func init() {
	cobra.EnableCommandSorting = false // listed in the order they are added

	if Version != "" {
		return
	}
	Version = "dev"
	if info, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(info.Main.Version, "v") {
		Version = strings.TrimPrefix(info.Main.Version, "v")
	}
}

// Exit codes.
const (
	exitError       = 1
	exitAuth        = 2 // not logged in, or the session expired
	exitInterrupted = 130
)

// errAborted: the user declined a confirmation.
var errAborted = errors.New("aborted")

// browserLogin is replaced in tests, which must never launch a browser.
var browserLogin = browser.Login

// account is what both kinds of session can do.
type account interface {
	Account(context.Context) (model.Object, error)
	Domains(context.Context) ([]model.Domain, error)
	Domain(ctx context.Context, ref string) (model.Domain, error)
	Zones(context.Context) ([]model.Zone, error)
}

// recordManager edits the records of one domain. Writes return a model.Record or
// the server's answer.
type recordManager interface {
	Domain() string
	Backend() string
	List(ctx context.Context, rtype, name *string) ([]model.Record, error)
	Get(ctx context.Context, id string) (model.Record, error)
	Add(context.Context, model.Fields) (any, error)
	Update(ctx context.Context, id string, seen *model.Record, f model.Fields) (any, error)
	Set(context.Context, model.Fields) (any, error)
	Delete(ctx context.Context, id string, seen *model.Record) (any, error)
}

// app is the state of one run.
type app struct {
	in       *bufio.Reader
	stdin    io.Reader
	out, err *printer

	baseURL, portalURL string
	json               bool
	started            bool // the command line was fine and the command runs
}

// Run executes the command line and returns the exit code.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &app{in: bufio.NewReader(stdin), stdin: stdin, out: newPrinter(stdout), err: newPrinter(stderr)}
	return a.run(ctx, args)
}

func (a *app) run(ctx context.Context, args []string) int {
	root := a.rootCmd()
	root.SetArgs(args)
	root.SetIn(a.stdin)
	root.SetOut(a.out.w)
	root.SetErr(a.err.w)
	cmd, err := root.ExecuteContextC(ctx)
	switch {
	case err == nil:
		return 0
	case a.started:
		return a.report(err)
	}
	if width := a.err.boxWidth(); width > 0 {
		a.err.usageError(cmd, err, width)
		return exitError
	}
	return a.report(fmt.Errorf("%w\nSee `%s --help`", err, cmd.CommandPath()))
}

// report prints an error and returns its exit code.
func (a *app) report(err error) int {
	red := func(format string, args ...any) { a.err.println(a.err.red(fmt.Sprintf(format, args...))) }
	switch {
	case errors.Is(err, context.Canceled):
		red("Interrupted.")
		return exitInterrupted
	case errors.Is(err, errAborted):
		red("Aborted.")
	case errors.Is(err, model.ErrSessionExpired) && os.Getenv("OXAHOST_COOKIE") != "":
		red("%s. The session comes from OXAHOST_COOKIE: replace it, or unset it to use `oxahost login`.", trimDot(err))
		return exitAuth
	case errors.Is(err, model.ErrSessionExpired):
		red("%s. Run `oxahost login` to sign in again.", trimDot(err))
		return exitAuth
	case errors.Is(err, model.ErrAuth):
		red("Authentication error: %s. Run `oxahost login`.", trimDot(err))
		return exitAuth
	case errors.Is(err, model.ErrNotSupported):
		a.err.println(a.err.yellow("Not supported: " + err.Error()))
	case errors.Is(err, model.ErrNetwork):
		red("Network error: %s", err)
	default:
		red("Error: %s", err)
	}
	return exitError
}

func trimDot(err error) string { return strings.TrimSuffix(err.Error(), ".") }

func (a *app) rootCmd() *cobra.Command {
	root := group("oxahost", "Unofficial CLI for Oxahost: domains and DNS from your terminal.")
	root.Version = Version
	root.SetVersionTemplate("oxahost {{.Version}}\n")
	root.SilenceErrors, root.SilenceUsage = true, true
	a.setHelp(root)
	flags := root.PersistentFlags()
	flags.StringVar(&a.baseURL, "base-url", hostbill.DefaultURL, "API base `URL`; any HostBill User API works (env OXAHOST_BASE_URL)")
	flags.StringVar(&a.portalURL, "portal-url", portal.DefaultURL, "client-area `URL` used by browser logins (env OXAHOST_PORTAL_URL)")
	flags.BoolVar(&a.json, "json", false, "print JSON")
	root.PersistentPreRun = func(cmd *cobra.Command, _ []string) {
		fromEnv(cmd, "base-url", "OXAHOST_BASE_URL")
		fromEnv(cmd, "portal-url", "OXAHOST_PORTAL_URL")
	}
	root.AddCommand(a.loginCmd(), a.logoutCmd(), a.whoamiCmd(), a.domainsCmd(), a.dnsCmd())
	a.prepare(root)
	return root
}

// prepare makes cmd and its subcommands list their options in the order they were
// defined, and note when they start.
func (a *app) prepare(cmd *cobra.Command) {
	cmd.Flags().SortFlags = false
	cmd.PersistentFlags().SortFlags = false
	for _, sub := range cmd.Commands() {
		a.prepare(sub)
	}
	if run := cmd.RunE; !cmd.HasSubCommands() {
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			a.started = true
			return run(cmd, args)
		}
	}
}

// group is a command that only holds other commands.
func group(use, short string) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return fmt.Errorf("unknown command %q", args[0])
		}
		return cmd.Help()
	}, Args: cobra.ArbitraryArgs}
}

// fromEnv sets a flag that was not given from an environment variable. The value
// is not made the flag's default, which --help would print.
func fromEnv(cmd *cobra.Command, flag, env string) {
	if v := os.Getenv(env); v != "" && !cmd.Flags().Changed(flag) {
		cmd.Flags().Set(flag, v)
	}
}

// ---------------------------------------------------------------- sessions

// storedPortal is the client area with the session saved by `oxahost login`.
func (a *app) storedPortal() (*portal.Client, error) {
	return portal.New(a.portalURL, nil, session.DefaultStore())
}

func (a *app) api() *hostbill.Client {
	return hostbill.New(a.baseURL, Version, session.DefaultStore())
}

// login returns the session to use: the one in $OXAHOST_COOKIE, else the stored
// browser session, else the stored API session.
func (a *app) login() (account, error) {
	if cookie := strings.TrimSpace(os.Getenv("OXAHOST_COOKIE")); cookie != "" {
		userAgent := strings.TrimSpace(os.Getenv("OXAHOST_USER_AGENT"))
		if userAgent == "" {
			return nil, model.Errorf(model.ErrAuth, "OXAHOST_COOKIE is set but OXAHOST_USER_AGENT is not; both are needed")
		}
		// Used as is, never written to disk.
		return portal.New(a.portalURL, session.NewCookie(cookie, userAgent), nil)
	}
	p, err := a.storedPortal()
	if err != nil {
		return nil, err
	}
	if p.Session() != nil {
		return p, nil
	}
	if api := a.api(); api.LoggedIn() {
		return api, nil
	}
	return nil, model.Errorf(model.ErrAuth, "Not logged in")
}

// apiLogin is login for commands that only the User API supports.
func (a *app) apiLogin(unsupported string) (*hostbill.Client, error) {
	acc, err := a.login()
	if err != nil {
		return nil, err
	}
	if api, ok := acc.(*hostbill.Client); ok {
		return api, nil
	}
	return nil, model.Errorf(model.ErrNotSupported, "%s", unsupported)
}

// ----------------------------------------------------------------- prompts

// confirm asks a yes/no question; anything but yes aborts.
func (a *app) confirm(format string, args ...any) error {
	for {
		a.err.print(fmt.Sprintf(format, args...) + " [y/N]: ")
		line, err := a.in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return nil
		case "":
			if err != nil {
				a.err.println("")
				return fmt.Errorf("%w: no answer (pass --yes to skip the question)", errNoAnswer)
			}
			return errAborted
		case "n", "no":
			return errAborted
		}
		if err != nil {
			return errAborted
		}
		a.err.println("Please answer y or n.")
	}
}

var errNoAnswer = errors.New("Nothing was changed")

// ask reads a line of input.
func (a *app) ask(prompt string) (string, error) {
	a.err.print(prompt + ": ")
	line, err := a.in.ReadString('\n')
	if line = strings.TrimSpace(line); line == "" {
		if err != nil {
			a.err.println("")
		}
		return "", fmt.Errorf("%s is required", prompt)
	}
	return line, nil
}
