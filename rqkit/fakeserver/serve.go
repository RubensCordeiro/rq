package fakeserver

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
)

func Serve(k Kind) error {
	c, err := ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	c.Stdout = os.Stdout
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s, err := Start(k, c)
	if err != nil {
		return err
	}
	<-ctx.Done()
	return s.Close()
}

func ConfigFromEnv(getenv func(string) string) (Config, error) {
	c := Config{
		Name:        getenv("RQ_FAKE_NAME"),
		Token:       getenv("RQ_ADMIN_TOKEN"),
		AdminCIDR:   getenv("RQ_ADMIN_CIDR"),
		ImageDigest: getenv("RQ_IMAGE_DIGEST"),
	}
	for _, v := range []struct{ name, value string }{
		{"RQ_FAKE_NAME", c.Name}, {"RQ_ADMIN_TOKEN", c.Token}, {"RQ_ADMIN_CIDR", c.AdminCIDR},
	} {
		if v.value == "" {
			return Config{}, fmt.Errorf("%s is not set", v.name)
		}
	}
	var err error
	if c.PublicPort, err = port(getenv, "RQ_PUBLIC_PORT", 8080); err != nil {
		return Config{}, err
	}
	if c.AdminPort, err = port(getenv, "RQ_ADMIN_PORT", 9000); err != nil {
		return Config{}, err
	}
	return c, nil
}

func port(getenv func(string) string, name string, fallback int) (int, error) {
	raw := getenv(name)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("%s %q is not a port number", name, raw)
	}
	return n, nil
}
