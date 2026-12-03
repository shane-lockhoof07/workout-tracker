package main

// Account commands, run in the API's container against DATABASE_URL:
//
//   create-user  --username U --name "Full Name" [--admin]
//   set-password --username U
//   set-admin    --username U --admin=true|false
//
// Passwords are read from the terminal without echo, or as one line from
// stdin when it is not a terminal (kubectl exec -i ... <<< "..."). They never
// appear on the command line, where process listings and shell history would
// keep them.

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"golang.org/x/term"

	"workout-tracker/internal"
	"workout-tracker/internal/auth"
	"workout-tracker/internal/db"
)

func accountCommand(name string, args []string) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	username := fs.String("username", "", "the account's username")
	full := fs.String("name", "", "display name (create-user)")
	admin := fs.Bool("admin", false, "administrator (create-user, set-admin)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	*username = strings.ToLower(strings.TrimSpace(*username))
	if !internal.ValidUsername(*username) {
		log.Printf("%s: --username: 2-32 lower-case letters, digits, . - _", name)
		return 2
	}
	if db.DSN() == "" {
		log.Printf("%s: DATABASE_URL is not set", name)
		return 2
	}
	conn, err := db.Connect(db.DSN())
	if err != nil {
		log.Printf("%s: %v", name, err)
		return 1
	}
	defer conn.Close()
	store := db.NewStore(conn).Auth()
	ctx := context.Background()

	audit := func(action string, id int, detail map[string]any) {
		e := internal.AuditEntry{At: timeNow(), Action: action, TargetType: "user",
			TargetID: fmt.Sprint(id), IP: "cli", Detail: detail}
		if err := store.Audit(ctx, e); err != nil {
			log.Printf("audit: %v", err)
		}
	}

	switch name {
	case "create-user":
		if strings.TrimSpace(*full) == "" {
			log.Printf("create-user: --name is required")
			return 2
		}
		hash, err := readNewPassword()
		if err != nil {
			log.Printf("create-user: %v", err)
			return 2
		}
		id, err := store.CreateAccount(ctx, *username, strings.TrimSpace(*full), *admin, hash)
		if errors.Is(err, internal.ErrUsernameTaken) {
			log.Printf("create-user: %q is taken (use set-password for an existing user)", *username)
			return 1
		}
		if err != nil {
			log.Printf("create-user: %v", err)
			return 1
		}
		audit("user.created", id, map[string]any{"username": *username, "admin": *admin})
		fmt.Printf("created %s (id %d, admin=%v)\n", *username, id, *admin)
	case "set-password":
		id, _, _, err := store.PasswordHash(ctx, *username)
		if err != nil {
			log.Printf("set-password: %q: %v", *username, err)
			return 1
		}
		hash, err := readNewPassword()
		if err != nil {
			log.Printf("set-password: %v", err)
			return 2
		}
		if err := errors.Join(store.SetPassword(ctx, id, hash), store.DeleteSessions(ctx, id, "")); err != nil {
			log.Printf("set-password: %v", err)
			return 1
		}
		audit("user.password_reset", id, nil)
		fmt.Printf("password set for %s (id %d); their other sessions were ended\n", *username, id)
	case "set-admin":
		id, _, _, err := store.PasswordHash(ctx, *username)
		if err != nil {
			log.Printf("set-admin: %q: %v", *username, err)
			return 1
		}
		if err := store.SetAdmin(ctx, id, *admin); err != nil {
			log.Printf("set-admin: %v", err)
			return 1
		}
		audit("user.updated", id, map[string]any{"admin": *admin})
		fmt.Printf("%s (id %d): admin=%v\n", *username, id, *admin)
	}
	return 0
}

func readNewPassword() (string, error) {
	var pw string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "New password: ")
		a, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(os.Stderr, "Again: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(a) != string(b) {
			return "", errors.New("the passwords do not match")
		}
		pw = string(a)
	} else {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password on stdin")
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	return auth.Hash(pw)
}
