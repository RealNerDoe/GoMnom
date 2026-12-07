// SPDX-License-Identifier: MPL-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// setEnv points the CLI at a temporary database and an empty env file.
func setEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	envFile := filepath.Join(dir, "empty.env")
	if err := os.WriteFile(envFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "data", "gomnom.db")
	t.Setenv("GOMNOM_ENV_FILE", envFile)
	t.Setenv("GOMNOM_DB_PATH", db)
	return db
}

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestMigrateBackupRestoreCycle(t *testing.T) {
	db := setEnv(t)
	if code, out, errOut := runCLI(t, "migrate"); code != 0 || !strings.Contains(out, "0 -> ") {
		t.Fatalf("migrate: %d %q %q", code, out, errOut)
	}
	backup := filepath.Join(filepath.Dir(db), "manual.db")
	if code, _, errOut := runCLI(t, "backup", backup); code != 0 {
		t.Fatalf("backup: %d %q", code, errOut)
	}
	if code, _, _ := runCLI(t, "restore", backup); code != 1 {
		t.Fatal("restore without --force over an existing database must fail")
	}
	if code, out, errOut := runCLI(t, "restore", "--force", backup); code != 0 || !strings.Contains(out, "previous database kept") {
		t.Fatalf("restore: %d %q %q", code, out, errOut)
	}
}

func TestUnknownCommandAndInvalidConfig(t *testing.T) {
	setEnv(t)
	if code, _, _ := runCLI(t, "frobnicate"); code != 2 {
		t.Fatalf("unknown command exit = %d", code)
	}
	t.Setenv("GOMNOM_UI_ENABLED", "perhaps")
	code, _, errOut := runCLI(t, "migrate")
	if code != 1 || !strings.Contains(errOut, "GOMNOM_UI_ENABLED") {
		t.Fatalf("invalid config: %d %q", code, errOut)
	}
}

func TestVersion(t *testing.T) {
	if code, out, _ := runCLI(t, "version"); code != 0 || strings.TrimSpace(out) == "" {
		t.Fatalf("version: %d %q", code, out)
	}
}

func runCLIWithStdin(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	var code int
	if args[0] == "user" {
		err := cmdUser(args[1:], strings.NewReader(stdin), &out)
		if err != nil {
			errOut.WriteString(err.Error())
			code = 1
		}
	} else {
		code = run(args, &out, &errOut)
	}
	return code, out.String(), errOut.String()
}

func TestUserCommands(t *testing.T) {
	setEnv(t)
	code, out, errOut := runCLIWithStdin(t, "a long enough password\n", "user", "create-owner",
		"--email", "Owner@Example.org", "--name", "Owner", "--household", "Home", "--password-stdin")
	if code != 0 || !strings.Contains(out, "owner@example.org") || !strings.Contains(out, `household "Home"`) {
		t.Fatalf("create-owner: %d %q %q", code, out, errOut)
	}
	if code, _, errOut := runCLIWithStdin(t, "a long enough password\n", "user", "create-owner",
		"--email", "owner@example.org", "--name", "Again", "--password-stdin"); code == 0 || !strings.Contains(errOut, "already in use") {
		t.Fatalf("duplicate owner: %d %q", code, errOut)
	}
	if code, _, errOut := runCLIWithStdin(t, "short\n", "user", "create-owner",
		"--email", "x@example.org", "--name", "X", "--password-stdin"); code == 0 || !strings.Contains(errOut, "password") {
		t.Fatalf("weak password: %d %q", code, errOut)
	}
	if code, _, errOut := runCLIWithStdin(t, "", "user", "create-owner", "--email", "x@example.org", "--name", "X"); code == 0 || !strings.Contains(errOut, "--password-stdin") {
		t.Fatalf("no terminal and no stdin flag: %d %q", code, errOut)
	}
	if code, out, errOut := runCLIWithStdin(t, "another long password\n", "user", "set-password",
		"--email", "owner@example.org", "--password-stdin"); code != 0 || !strings.Contains(out, "signed out") {
		t.Fatalf("set-password: %d %q %q", code, out, errOut)
	}
	if code, _, errOut := runCLIWithStdin(t, "another long password\n", "user", "set-password",
		"--email", "nobody@example.org", "--password-stdin"); code == 0 || !strings.Contains(errOut, "no account") {
		t.Fatalf("unknown account: %d %q", code, errOut)
	}
}

func TestSeedCommand(t *testing.T) {
	setEnv(t)
	code, out, errOut := runCLIWithStdin(t, "a long enough password\n", "user", "create-owner",
		"--email", "owner@example.org", "--name", "Owner", "--password-stdin")
	if code != 0 {
		t.Fatalf("create-owner: %q", errOut)
	}
	id := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f-]{27}`).FindString(out[strings.Index(out, "household"):])
	if id == "" {
		t.Fatalf("no household ID in %q", out)
	}
	if code, out, errOut := runCLIWithStdin(t, "", "seed", "--household", id); code != 0 || !strings.Contains(out, "added 33 starter recipes, 0 already") {
		t.Fatalf("seed: %d %q %q", code, out, errOut)
	}
	if code, out, _ := runCLIWithStdin(t, "", "seed", "--household", id); code != 0 || !strings.Contains(out, "added 0 starter recipes, 33 already") {
		t.Fatalf("second seed: %d %q", code, out)
	}
	if code, _, errOut := runCLIWithStdin(t, "", "seed", "--household", "nope"); code == 0 || !strings.Contains(errOut, "no household") {
		t.Fatalf("unknown household: %d %q", code, errOut)
	}
	if code, _, _ := runCLIWithStdin(t, "", "seed"); code == 0 {
		t.Fatal("missing --household accepted")
	}
}

func TestNutritionImport(t *testing.T) {
	setEnv(t)
	dir := t.TempDir()
	good := filepath.Join(dir, "good.csv")
	if err := os.WriteFile(good, []byte("ingredient_id,kcal,protein,fat,carbs,salt,source_ref\nred_lentils,350,24,1.5,50,,FDC 172420\nonion,40,\"1,1\",0.1,9,0,\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runCLIWithStdin(t, "", "nutrition", "import", "--source", "USDA FoodData Central", "--as-of", "2026-04", good); code != 0 ||
		!strings.Contains(out, "2 ingredients") {
		t.Fatalf("import: %d %q %q", code, out, errOut)
	}
	bad := filepath.Join(dir, "bad.csv")
	if err := os.WriteFile(bad, []byte("ingredient_id,kcal\nunicorn,100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLIWithStdin(t, "", "nutrition", "import", "--source", "x", bad); code == 0 || !strings.Contains(errOut, "unicorn") {
		t.Fatalf("unknown ingredient: %d %q", code, errOut)
	}
	if code, _, _ := runCLIWithStdin(t, "", "nutrition", "import", good); code == 0 {
		t.Fatal("missing --source accepted")
	}
}

func TestOperatorCommands(t *testing.T) {
	setEnv(t)
	if code, _, errOut := runCLIWithStdin(t, "a long enough password\n", "user", "create-owner",
		"--email", "owner@example.org", "--name", "Owner", "--household", "Ferienhaus", "--password-stdin"); code != 0 {
		t.Fatalf("create-owner: %q", errOut)
	}
	code, out, _ := runCLIWithStdin(t, "", "user", "list")
	if code != 0 || !strings.Contains(out, "owner@example.org") || !strings.Contains(out, "active") {
		t.Fatalf("user list: %d %q", code, out)
	}
	if code, out, _ := runCLIWithStdin(t, "", "user", "disable", "--email", "owner@example.org"); code != 0 || !strings.Contains(out, "disabled") {
		t.Fatalf("disable: %d %q", code, out)
	}
	if _, out, _ := runCLIWithStdin(t, "", "user", "list"); !strings.Contains(out, "disabled") {
		t.Fatalf("not shown as disabled: %q", out)
	}
	if code, _, _ := runCLIWithStdin(t, "", "user", "enable", "--email", "owner@example.org"); code != 0 {
		t.Fatal("enable failed")
	}
	code, out, _ = runCLIWithStdin(t, "", "household", "list")
	id := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f-]{27}`).FindString(out)
	if code != 0 || id == "" || !strings.Contains(out, "Ferienhaus") {
		t.Fatalf("household list: %d %q", code, out)
	}
	if code, _, errOut := runCLIWithStdin(t, "", "household", "delete", "--id", id, "--name", "Ferien"); code == 0 || !strings.Contains(errOut, "does not match") {
		t.Fatalf("delete with wrong name: %d %q", code, errOut)
	}
	if code, out, _ := runCLIWithStdin(t, "", "household", "delete", "--id", id, "--name", "Ferienhaus"); code != 0 || !strings.Contains(out, "deleted") {
		t.Fatalf("delete: %d %q", code, out)
	}
}
