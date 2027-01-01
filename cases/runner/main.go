package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

type played struct {
	name string
	last outcome
	late []outcome
	err  error
}

func main() {
	if len(os.Args) > 2 {
		fmt.Fprintln(os.Stderr, "Name one language, or none for all of them.")
		os.Exit(2)
	}
	passed, err := playLanguages(os.Stdout, ".", os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if err != nil || !passed {
		os.Exit(1)
	}
}

func playLanguages(out io.Writer, folder string, names []string) (bool, error) {
	languages := map[string]Language{}
	if err := readStrictly(filepath.Join(folder, "languages.json"), &languages); err != nil {
		return false, fmt.Errorf("languages.json: %w", err)
	}
	cases, err := readCases(folder)
	if err != nil {
		return false, err
	}
	if len(names) == 0 {
		names = slices.Sorted(maps.Keys(languages))
	}
	all := true
	for _, name := range names {
		language, there := languages[name]
		if !there {
			return false, fmt.Errorf("languages.json has no line for %s", name)
		}
		passed, err := playEveryCase(out, folder, name, language, cases)
		if err != nil {
			return false, fmt.Errorf("%s: %w", name, err)
		}
		all = all && passed
	}
	return all, nil
}

func (l Language) build(folder string) error {
	if len(l.Build) == 0 {
		return nil
	}
	build := exec.Command(l.Build[0], l.Build[1:]...)
	build.Dir = folder
	if said, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("it does not build: %w\n%s", err, said)
	}
	return nil
}

func playEveryCase(out io.Writer, folder, name string, language Language, cases []Case) (bool, error) {
	if len(language.Run) == 0 || len(language.Passes) == 0 {
		return false, fmt.Errorf("its line needs `run` and `passes`")
	}
	for _, part := range language.Passes {
		if !slices.ContainsFunc(cases, func(c Case) bool { return c.Part == part }) {
			return false, fmt.Errorf("`passes` names a part that has no case: %s", part)
		}
	}
	if err := language.build(folder); err != nil {
		return false, err
	}
	temporary, err := os.MkdirTemp("", "shared-cases-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(temporary)
	trust, err := newTrust(temporary)
	if err != nil {
		return false, err
	}

	var built []Case
	var notBuilt []string
	for _, c := range cases {
		if slices.Contains(language.Passes, c.Part) {
			built = append(built, c)
		} else {
			notBuilt = append(notBuilt, c.Name)
		}
	}
	results := make([]played, 2*len(built))
	var running sync.WaitGroup
	places := make(chan struct{}, max(2, runtime.NumCPU()/2))
	for at := range results {
		running.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			c, offersHTTP2 := built[at/2], at%2 == 0
			protocol := "HTTP/1.1"
			if offersHTTP2 {
				protocol = "HTTP/2"
			}
			results[at].name = c.Name + " over " + protocol
			results[at].last, results[at].late, results[at].err = playUntilItCounts(func() (outcome, error) {
				return play(c, language, folder, offersHTTP2, trust, waits.lookAtLinux)
			})
		})
	}
	running.Wait()

	failed := 0
	for _, result := range results {
		if result.err != nil {
			return false, fmt.Errorf("%s: %w", result.name, result.err)
		}
		if len(result.last.differences) == 0 {
			fmt.Fprintf(out, "%s: %s: passes\n", name, result.name)
		} else {
			failed++
			fmt.Fprintf(out, "%s: %s: FAILS\n  %s\n", name, result.name, strings.Join(result.last.differences, "\n  "))
		}
		for _, play := range result.late {
			fmt.Fprintf(out, "  played again, after %.1f seconds of waiting for a processor and: %s\n", play.waited.Seconds(), play.differences[0])
		}
	}
	for _, c := range notBuilt {
		fmt.Fprintf(out, "%s: %s: not built yet\n", name, c)
	}
	fmt.Fprintf(out, "%s: %d pass, %d fail, %d not built yet\n", name, len(results)-failed, failed, len(notBuilt))
	return failed == 0, nil
}
