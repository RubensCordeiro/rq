package main

import (
	"flag"
	"fmt"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

const msgNotSentModified = "This run is not sent: integrity is modified."

func unsafeFlag(fs *flag.FlagSet, a *Args) { fs.BoolVar(&a.Unsafe, "unsafe", false, "") }

// Call it before reading any Quest file, so an edited or deleted one is named rather than failing to parse.
func checkIntegrity(env Env, args Args) (string, error) {
	quest, err := env.Repo.ResolveQuest(env.Quest, env.Cwd)
	if err != nil {
		return "", err
	}
	modified, err := env.Repo.ModifiedGateFiles(quest)
	if err != nil {
		return "", err
	}
	*env.modified = append([]string{}, modified...)
	if len(modified) == 0 {
		return results.IntegrityOK, nil
	}
	names := strings.Join(modified, ", ")
	if !args.Unsafe {
		return "", playerError("You edited %s. rq update shows the diff, or use --unsafe.", names)
	}
	fmt.Fprintf(env.Progress(), "integrity: %s (%s)\n", results.IntegrityModified, names)
	return results.IntegrityModified, nil
}

// A nil list means the command checked nothing, so it reports nothing.
func addIntegrity(obj map[string]any, modified []string) {
	if modified == nil {
		return
	}
	obj["modified_files"] = modified
	if _, ok := obj["integrity"]; ok {
		return
	}
	obj["integrity"] = results.IntegrityOK
	if len(modified) > 0 {
		obj["integrity"] = results.IntegrityModified
	}
}
