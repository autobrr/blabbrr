package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/rs/zerolog"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/s0up4200/blabbrr/internal/api"
	"github.com/s0up4200/blabbrr/internal/auth"
	"github.com/s0up4200/blabbrr/internal/oidc"
)

type oidcSettings struct {
	provider                            oidc.Config
	secretFile, subject, email          string
	enabled, disableLogin, autoRedirect string
}

func oidcFlags(flags *pflag.FlagSet) {
	flags.Bool("oidc-enabled", false, "enable OpenID Connect sign-in, creating the account without a password if none exists")
	flags.String("oidc-issuer", "", "OpenID Connect issuer URL")
	flags.String("oidc-client-id", "", "registered client ID")
	flags.String("oidc-client-secret", "", "registered client secret")
	flags.String("oidc-client-secret-file", "", "read the registered client secret from this file instead of --oidc-client-secret")
	flags.String("oidc-redirect-url", "", "public callback URL ending in /api/auth/oidc/callback")
	flags.String("oidc-allowed-subject", "", "restrict sign-in to this exact provider subject")
	flags.String("oidc-allowed-email", "", "restrict sign-in to this verified email address")
	flags.Bool("oidc-disable-built-in-login", false, "require OpenID Connect even when a password exists")
	flags.Bool("oidc-auto-redirect", false, "request automatic OpenID Connect sign-in on the web")
}

func loadOIDC(config *viper.Viper) oidcSettings {
	return oidcSettings{
		provider: oidc.Config{
			Issuer:       config.GetString("oidc-issuer"),
			ClientID:     config.GetString("oidc-client-id"),
			ClientSecret: config.GetString("oidc-client-secret"),
			RedirectURL:  config.GetString("oidc-redirect-url"),
		},
		secretFile:   config.GetString("oidc-client-secret-file"),
		subject:      config.GetString("oidc-allowed-subject"),
		email:        config.GetString("oidc-allowed-email"),
		enabled:      config.GetString("oidc-enabled"),
		disableLogin: config.GetString("oidc-disable-built-in-login"),
		autoRedirect: config.GetString("oidc-auto-redirect"),
	}
}

func (s oidcSettings) loginFlags() (bool, auth.Options, error) {
	var enabled bool
	var options auth.Options
	for _, flag := range []struct {
		name, value string
		dest        *bool
	}{
		{"oidc-enabled", s.enabled, &enabled},
		{"oidc-disable-built-in-login", s.disableLogin, &options.DisableBuiltInLogin},
		{"oidc-auto-redirect", s.autoRedirect, &options.AutoRedirect},
	} {
		if flag.value == "" {
			continue
		}
		value, err := strconv.ParseBool(flag.value)
		if err != nil {
			return false, options, fmt.Errorf("%s must be true or false", flag.name)
		}
		*flag.dest = value
	}
	return enabled, options, nil
}

func (s oidcSettings) configure(base api.Base, public api.Public, log zerolog.Logger) (*oidc.Provider, auth.Options, error) {
	enabled, options, err := s.loginFlags()
	if err != nil {
		return nil, options, err
	}
	if s.subject != "" && s.email != "" {
		return nil, options, errors.New("set only one of oidc-allowed-email and oidc-allowed-subject")
	}
	if s.secretFile != "" {
		data, err := os.ReadFile(s.secretFile)
		if err != nil || len(strings.TrimSpace(string(data))) == 0 {
			return nil, options, errors.New("the OIDC client secret file must be readable and nonempty")
		}
		s.provider.ClientSecret = strings.TrimRight(string(data), "\r\n")
	}
	if !enabled {
		if options.DisableBuiltInLogin || options.AutoRedirect {
			return nil, options, errors.New("disabling password sign-in or requesting automatic redirect requires oidc-enabled")
		}
		return nil, options, nil
	}
	if !public.MatchesCallback(s.provider.RedirectURL) {
		return nil, options, errors.New("the OIDC redirect URL must match the public URL")
	}
	provider, err := oidc.New(s.provider, base.OIDCCallback())
	if err != nil {
		return nil, options, err
	}
	options.OIDC, err = auth.NewOIDCPolicy(s.provider.Issuer, s.subject, s.email)
	if err != nil {
		return nil, options, err
	}
	if s.subject == "" && s.email == "" {
		log.Warn().Msg("Everyone the provider admits to this client can read the same private chats and use the same IRC connections.")
	}
	return provider, options, nil
}
