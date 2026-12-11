package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
)

var loginCommand = command{
	name:    "login",
	summary: "store a token from the settings page (--token <t>, or --token - to read stdin)",
	flags: func(fs *flag.FlagSet, a *Args) {
		fs.Func("token", "", func(v string) error {
			a.Token, a.TokenSet = v, true
			return nil
		})
	},
	run: runLogin,
}

var logoutCommand = command{
	name:    "logout",
	summary: "remove the stored token (--all for every server)",
	flags: func(fs *flag.FlagSet, a *Args) {
		fs.BoolVar(&a.All, "all", false, "")
	},
	run: runLogout,
}

func runLogin(ctx context.Context, env Env, args Args) (Report, error) {
	var token string
	var err error
	if !args.TokenSet {
		token, err = deviceLogin(ctx, env, env.api())
	} else {
		token, err = readToken(env, args.Token)
	}
	if err != nil {
		return Report{}, err
	}
	who, err := env.api().Me(ctx, token)
	if err != nil {
		return Report{}, err
	}
	creds, err := readCredentials(env.ConfigDir)
	if err != nil {
		return Report{}, err
	}
	creds[originOf(env.Server)] = credential{
		Token:   token,
		Label:   who.Label,
		SavedAt: env.Now().UTC().Format(time.RFC3339),
	}
	if err := writeCredentials(env.ConfigDir, creds); err != nil {
		return Report{}, err
	}
	server := displayServer(env.Server)
	return Report{
		Text:   fmt.Sprintf("Logged in as %s on %s", who.Email, server),
		Fields: map[string]any{"server": server, "email": who.Email, "label": who.Label},
	}, nil
}

func readToken(env Env, flagValue string) (string, error) {
	token := flagValue
	if token == "-" {
		data, err := io.ReadAll(io.LimitReader(env.Stdin, 4096))
		if err != nil {
			return "", fmt.Errorf("cannot read the token from stdin: %w", err)
		}
		token = string(data)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", playerError("no token given; create one on the settings page and run rq login --token <token>")
	}
	return token, nil
}

func runLogout(_ context.Context, env Env, args Args) (Report, error) {
	creds, err := readCredentials(env.ConfigDir)
	if err != nil {
		return Report{}, err
	}
	origin := originOf(env.Server)
	changed := false
	if args.All {
		changed = len(creds) > 0
		creds = map[string]credential{}
	} else if _, ok := creds[origin]; ok {
		delete(creds, origin)
		changed = true
	}
	if changed {
		if err := writeCredentials(env.ConfigDir, creds); err != nil {
			return Report{}, err
		}
	}
	return Report{
		Text:   "Token removed here. It still works until you revoke it on the settings page.",
		Fields: map[string]any{"removed": changed},
	}, nil
}
