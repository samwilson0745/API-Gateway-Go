// Command tokengen mints a JWT for exercising the gateway's protected
// routes during local development. It reuses the same signing secret and
// issuer as the running gateway (read from the gateway config file by
// default) so a token generated here is guaranteed to validate against it.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/sohamdebmajumder/api-gateway/internal/auth"
	"github.com/sohamdebmajumder/api-gateway/internal/config"
)

func main() {
	configPath := flag.String("config", "configs/gateway.yaml", "gateway config file to read the JWT secret/issuer from")
	secret := flag.String("secret", "", "JWT signing secret (overrides the value from -config)")
	issuer := flag.String("issuer", "", "JWT issuer (overrides the value from -config)")
	userID := flag.String("user-id", "test-user", "user_id claim")
	email := flag.String("email", "test@example.com", "email claim")
	role := flag.String("role", "member", "role claim")
	ttl := flag.Duration("ttl", time.Hour, "token lifetime")
	asHeader := flag.Bool("header", false, "print a ready-to-use 'Authorization: Bearer <token>' line instead of the bare token")
	flag.Parse()

	resolvedSecret, resolvedIssuer := *secret, *issuer
	if resolvedSecret == "" || resolvedIssuer == "" {
		cfgManager, err := config.Load(*configPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "tokengen: failed to load %s: %v\n", *configPath, err)
			fmt.Fprintln(os.Stderr, "tokengen: pass -secret and -issuer explicitly to skip loading a config file")
			os.Exit(1)
		}
		cfg := cfgManager.Get()
		if resolvedSecret == "" {
			resolvedSecret = cfg.Auth.JWTSecret
		}
		if resolvedIssuer == "" {
			resolvedIssuer = cfg.Auth.JWTIssuer
		}
	}

	token, err := auth.GenerateToken(resolvedSecret, resolvedIssuer, *userID, *email, *role, *ttl)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tokengen: failed to generate token: %v\n", err)
		os.Exit(1)
	}

	if *asHeader {
		fmt.Printf("Authorization: Bearer %s\n", token)
		return
	}
	fmt.Println(token)
}
