package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/cli/internal/auth"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/config"
	"github.com/LaplacianAI/openarity/apps/cli/internal/credential"
	"github.com/LaplacianAI/openarity/apps/cli/internal/credential/store"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
	"github.com/LaplacianAI/openarity/apps/cli/internal/theme"
	"github.com/LaplacianAI/openarity/apps/cli/internal/ui"
)

// RoomStart is how long the brain waits for a command server's sandbox room
// before it says the room did not start in time; then the server has 15
// seconds to list its tools, and the brain 15 to answer; an apply shares
// that window among the servers it wrote. Keep it in step with the brain's
// discovery.Budget and its discover and apply routes in openapi.yaml: the
// modules share nothing else. SlowTimeout is a minute past it, so the
// brain's answer always comes first. It counts from when the request is
// sent, so for an apply it covers the write before the discovery too: the
// brain answers within 4m35s of its write, leaving about 25 seconds for it.
const (
	RoomStart   = 4 * time.Minute
	SlowTimeout = RoomStart + time.Minute
)

// requestTimeout bounds one request to the brain, slowRequestTimeout one it
// answers only after a sandbox room starts. Vars only so a test can shorten
// them.
var (
	requestTimeout     = 30 * time.Second
	slowRequestTimeout = SlowTimeout
)

type Options struct {
	Stdout io.Writer
	Stderr io.Writer
	Styles *ui.Styles
	Out    printer.Printer

	ServerFlag     string
	TokenFlag      string
	OutputFlag     string
	NonInteractive bool

	Saved    config.Config
	Settings config.Settings

	Credentials credential.Store
	credential  credential.Credential

	bare *client.ClientWithResponses
}

func (o *Options) SaveLogin(token *auth.Token) error {
	name := o.Saved.ActiveName()
	if name == "" {
		return errors.New(
			"there is no context to log in to — run `oa context create <name> --server <address>`")
	}

	cred := credential.Credential{
		Token:   token.Access,
		Refresh: token.Refresh,
		Expiry:  token.Expiry,
	}
	if err := o.Credentials.Set(name, cred); err != nil {
		return err
	}
	o.credential = cred

	return nil
}

func NewOptions(stdout, stderr io.Writer) *Options {
	return &Options{Stdout: stdout, Stderr: stderr}
}

func (o *Options) renewIfExpired(ctx context.Context) error {
	if o.Settings.Token.Source != o.Credentials.Location() {
		return nil
	}
	if !o.credential.IsExpired(time.Now()) || !o.credential.CanRefresh() {
		return nil
	}

	provider, err := o.Provider(ctx)
	if err != nil {
		return err
	}

	token, err := provider.Refresh(ctx, o.credential.Refresh)
	if err != nil {
		if errors.Is(err, auth.ErrRefreshRejected) {
			_ = o.Credentials.Delete(o.Saved.ActiveName())
		}
		return err
	}

	renewed := credential.Credential{
		Token:   token.Access,
		Refresh: token.Refresh,
		Expiry:  token.Expiry,
	}
	if err := o.Credentials.Set(o.Saved.ActiveName(), renewed); err != nil {
		return err
	}
	o.credential = renewed

	return nil
}

func (o *Options) Provider(ctx context.Context) (*auth.Provider, error) {
	res, err := o.bare.GetAuthConfigWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("ask the server how to authenticate: %w", err)
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf(
			"the server did not say how to authenticate: %s", res.HTTPResponse.Status)
	}

	if res.JSON200.Oidc == nil {
		return nil, fmt.Errorf(
			"%s has no identity provider configured, so there is nothing to log in to",
			o.Settings.Server.Value)
	}

	return auth.NewProvider(ctx, &http.Client{Timeout: requestTimeout},
		res.JSON200.Oidc.Issuer, res.JSON200.Oidc.ClientID)
}

func (o *Options) Load() error {
	saved, err := config.Load()
	if err != nil {
		return err
	}
	o.Saved = saved

	dir, err := config.Dir()
	if err != nil {
		return err
	}
	o.Credentials = store.Open(dir)

	o.credential, err = o.Credentials.Get(saved.ActiveName())
	if err != nil {
		return err
	}

	path, _ := config.Path()
	o.Settings = config.Resolve(config.Input{
		ServerFlag:         o.ServerFlag,
		TokenFlag:          o.TokenFlag,
		OutputFlag:         o.OutputFlag,
		Env:                os.Getenv,
		Saved:              saved,
		Path:               path,
		Credential:         o.credential,
		CredentialLocation: o.Credentials.Location(),
	})

	chosenTheme, _ := theme.Parse(o.Settings.Theme.Value)
	o.Styles = ui.New(o.Stdout, chosenTheme)

	chosenOutput, ok := output.Parse(o.Settings.Output.Value)
	if !ok {
		return fmt.Errorf("%q is not an output format — use one of %s",
			o.Settings.Output.Value, output.Names())
	}
	o.Out = printer.New(o.Stdout, chosenOutput)

	o.bare, err = NewClient(o.Settings.Server.Value)
	return err
}

func (o *Options) API(ctx context.Context) (*client.ClientWithResponses, error) {
	return o.authenticated(ctx, &http.Client{Timeout: requestTimeout})
}

// SlowAPI is API for a request the brain may take minutes to answer, because
// it starts a sandbox room first. Giving up sooner does not save the wait: a
// discover ends the room with the request, and its work is lost; an apply
// goes on without its caller, who then loses only the answer.
func (o *Options) SlowAPI(ctx context.Context) (*client.ClientWithResponses, error) {
	return o.authenticated(ctx, &http.Client{Timeout: slowRequestTimeout})
}

// Stream is API for a response that is read for as long as it lasts — a run's
// events. A whole-request timeout would cut it off mid-run, so only the wait
// for the headers is bounded; the caller's context is what ends it.
func (o *Options) Stream(ctx context.Context) (*client.ClientWithResponses, error) {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("the default HTTP transport has been replaced")
	}
	transport = transport.Clone()
	transport.ResponseHeaderTimeout = requestTimeout

	return o.authenticated(ctx, &http.Client{Transport: transport})
}

func (o *Options) authenticated(ctx context.Context, hc *http.Client) (*client.ClientWithResponses, error) {
	if err := o.renewIfExpired(ctx); err != nil {
		return nil, err
	}

	token, err := auth.Resolve(
		ctx, o.bare, o.Settings.Server.Value, o.TokenFlag, o.credential.Token, os.Getenv)
	if err != nil {
		return nil, err
	}

	return newClient(o.Settings.Server.Value, hc, client.WithRequestEditorFn(
		func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+token)
			return nil
		},
	))
}

func (o *Options) WarnOverride(setting config.Setting) error {
	if strings.HasPrefix(setting.Source, "OPENARITY_") {
		fmt.Fprintln(o.Stdout, o.Styles.Warn.Render(
			setting.Source+" is set and overrides this for the current shell"))
	}
	return nil
}

func NewClient(server string, opts ...client.ClientOption) (*client.ClientWithResponses, error) {
	return newClient(server, &http.Client{Timeout: requestTimeout}, opts...)
}

func newClient(server string, hc *http.Client, opts ...client.ClientOption) (*client.ClientWithResponses, error) {
	opts = append(opts, client.WithHTTPClient(hc))

	api, err := client.NewClientWithResponses(server, opts...)
	if err != nil {
		return nil, fmt.Errorf("%s is not a usable address: %w", server, err)
	}
	return api, nil
}
