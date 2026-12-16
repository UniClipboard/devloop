package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/UniClipboard/devloop/internal/policy"
	"github.com/UniClipboard/devloop/internal/resource"
)

func resourceCLI(args []string) int {
	home, err := resolveHomeDir("")
	var plan []byte
	if err == nil && len(args) > 0 && args[0] == "verify" {
		args, plan, err = verificationPlan(args[1:])
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
	}
	if err == nil {
		err = resource.Run(context.Background(), home, args, plan)
	}
	if err == nil {
		return 0
	}
	var failed *exec.ExitError
	if errors.As(err, &failed) && failed.ExitCode() >= 0 {
		return failed.ExitCode()
	}
	fmt.Fprintln(os.Stderr, err)
	return 1
}

// Match the trusted base policy against both sides of renames. Commands come
// from the operator, never from a candidate checkout or its configuration.
func verificationPlan(args []string) ([]string, []byte, error) {
	f := flag.NewFlagSet("devloop resource verify", flag.ContinueOnError)
	base := f.String("base", "", "trusted base commit (full SHA)")
	head := f.String("head", "", "candidate commit (full SHA)")
	gate := f.String("gate", "gate3", "gate2 or gate3")
	commands := f.String("commands", "", "private JSON file mapping profile IDs to argv arrays")
	out := f.String("out", "", "new output directory")
	if err := f.Parse(args); err != nil {
		return nil, nil, err
	}
	sha := regexp.MustCompile("^[0-9a-f]{40}$")
	if f.NArg() != 0 || !sha.MatchString(*base) || !sha.MatchString(*head) || !slices.Contains([]string{"gate2", "gate3"}, *gate) || *commands == "" || *out == "" {
		return nil, nil, errors.New("expected --base SHA --head SHA --gate gate2|gate3 --commands FILE --out NEW_DIRECTORY")
	}
	cfg, found, err := policy.LoadFromGitRef("", *base)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, nil, errors.New("no policy at the trusted base")
	}
	diff, err := exec.Command("git", "diff", "--name-only", "--no-renames", "-z", *base+"..."+*head, "--").Output()
	if err != nil {
		return nil, nil, errors.New("cannot compare resource verification commits")
	}
	eval := cfg.Evaluate(policy.EvalInput{Files: strings.Split(string(diff), "\x00")})
	profiles := slices.DeleteFunc(eval.VerificationProfiles, func(p policy.VerificationProfile) bool { return !slices.Contains(p.AppliesTo, *gate) })
	if len(profiles) == 0 {
		return nil, nil, errors.New("no matching verification profiles")
	}
	plan, err := json.Marshal(profiles)
	return []string{"verify", "--base", *base, "--head", *head, "--gate", *gate, "--commands", *commands, "--out", *out}, plan, err
}
