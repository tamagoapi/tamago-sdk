package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	timeLimitWhenUnset        = 30 * time.Second
	reese84TimeLimitWhenUnset = 60 * time.Second
	graceOnTheTimeLimit       = time.Second
	atOnce                    = 2 * time.Second
	longestStart              = time.Minute
	longestEnding             = 10 * time.Second
	untilNoticed              = 200 * time.Millisecond
	largestResult             = 1 << 20
	aNewNumber                = "{javascript_math_random}"
)

type Language struct {
	Build  []string `json:"build"`
	Run    []string `json:"run"`
	Passes []string `json:"passes"`
}

func seconds(value any) time.Duration {
	number, _ := value.(float64)
	return time.Duration(number * float64(time.Second))
}

func (c Case) callsWithTamagoFirst() []Call {
	if c.Caller[0].Calls == "Tamago" {
		return slices.Clone(c.Caller)
	}
	made := Call{Calls: "Tamago", With: map[string]any{"api_key": "made-up API key"}, Gets: map[string]any{}}
	return append([]Call{made}, c.Caller...)
}

func play(c Case, language Language, folder string, offersHTTP2 bool, trust *Trust, look look) (outcome, error) {
	calls := c.callsWithTamagoFirst()
	made := calls[0].With
	tamago, err := startTamago(c, offersHTTP2, trust.certificate, made)
	if err != nil {
		return outcome{}, err
	}
	defer tamago.stop()
	elsewhere, err := startElsewhere()
	if err != nil {
		return outcome{}, err
	}
	defer elsewhere.stop()

	with := map[string]any{"address": tamago.address}
	for name, value := range made {
		if name != "address" {
			with[name] = value
		}
	}
	calls[0].With = with
	timeLimit := timeLimitWhenUnset
	if strings.HasPrefix(c.Name, "reese84/") {
		timeLimit = reese84TimeLimitWhenUnset
	}
	if limit := seconds(made["time_limit"]); limit > 0 {
		timeLimit = limit
	}

	program, err := startProgram(language, folder, elsewhere.address(), trust.file, look)
	if err != nil {
		return outcome{}, err
	}
	before, err := program.waited()
	differences := program.starts()
	if len(differences) == 0 {
		var errWhenReady error
		before, errWhenReady = program.waited()
		err = errors.Join(err, errWhenReady)
		differences = program.makeCalls(calls, tamago, timeLimit)
	}
	ending, waited, errAtTheEnd := program.end()
	differences = append(differences, ending...)
	differences = append(differences, tamago.allDifferences()...)
	differences = append(differences, elsewhere.differences()...)
	return outcome{differences, tamago.wasAskedTooSoon(), waited - before}, errors.Join(err, errAtTheEnd)
}

type program struct {
	command *exec.Cmd
	stdin   io.WriteCloser
	results chan []byte
	look    look
	seen    waits
	stderr  bytes.Buffer
}

func startProgram(language Language, folder, elsewhere, trusted string, look look) (*program, error) {
	p := &program{command: exec.Command(language.Run[0], language.Run[1:]...), results: make(chan []byte), look: look, seen: waits{}}
	p.command.Dir = folder
	p.command.Env = append(os.Environ(),
		"SSL_CERT_FILE="+trusted, "NODE_EXTRA_CA_CERTS="+trusted,
		"HTTP_PROXY="+elsewhere, "HTTPS_PROXY="+elsewhere, "ALL_PROXY="+elsewhere, "NO_PROXY=127.0.0.1",
		"http_proxy="+elsewhere, "https_proxy="+elsewhere, "all_proxy="+elsewhere, "no_proxy=127.0.0.1",
	)
	p.command.Stderr = &p.stderr
	p.command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var err error
	if p.stdin, err = p.command.StdinPipe(); err != nil {
		return nil, err
	}
	stdout, err := p.command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := p.command.Start(); err != nil {
		return nil, err
	}
	go func() {
		defer close(p.results)
		lines := bufio.NewScanner(stdout)
		lines.Buffer(nil, largestResult)
		for lines.Scan() {
			p.results <- bytes.Clone(lines.Bytes())
		}
	}()
	return p, nil
}

func (p *program) starts() []string {
	select {
	case line, there := <-p.results:
		if there {
			return resultDifferences("starting", line, map[string]any{"ready": true})
		}
	case <-time.After(longestStart):
	}
	return []string{"starting: the program does not say that it is ready"}
}

func (p *program) makeCalls(calls []Call, tamago *Tamago, timeLimit time.Duration) []string {
	var differences []string
	numbers := map[string]bool{}
	for number, call := range calls {
		place := fmt.Sprintf("call %d, %s", number, call.Calls)
		if number == 0 {
			place = "making Tamago"
			tamago.isMadeNow()
		}
		if !waitUntil(longestEnding, func() bool { return tamago.hasBeenAskedForRules(call.WaitsForTheRules) }) {
			return append(differences, fmt.Sprintf("%s: the rules were not asked for %d times by then", place, call.WaitsForTheRules))
		}
		askedBefore := tamago.startsACall()
		line, err := json.Marshal(map[string]any{"calls": call.Calls, "with": call.With})
		if err != nil {
			return append(differences, fmt.Sprintf("%s: %v", place, err))
		}
		started := time.Now()
		if _, err := p.stdin.Write(append(line, '\n')); err != nil {
			return append(differences, fmt.Sprintf("%s: the program takes no more calls", place))
		}
		var result []byte
		var there bool
		select {
		case result, there = <-p.results:
		case <-time.After(timeLimit + longestEnding):
		}
		if !there {
			return append(differences, fmt.Sprintf("%s: hands nothing back", place))
		}
		ended := time.Now()
		asked, lastAnswered := tamago.progress()
		if took := ended.Sub(started); number > 0 && took > timeLimit+graceOnTheTimeLimit {
			differences = append(differences, fmt.Sprintf("%s: takes %.1f seconds, longer than the time limit of %.1f", place, took.Seconds(), timeLimit.Seconds()))
		}
		if after := ended.Sub(lastAnswered); asked > askedBefore && after > atOnce {
			differences = append(differences, fmt.Sprintf("%s: hands its result back %.1f seconds after Tamago's last answer, not at once", place, after.Seconds()))
		}
		result, made, there := takeTheNumberOut(result, call.Gets)
		if there && !isAsJavaScriptWritesIt(made) {
			differences = append(differences, fmt.Sprintf("%s: the number in the address of `then_fetch` is %q, not written as JavaScript writes one drawn at random", place, made))
		}
		if there && numbers[made] {
			differences = append(differences, fmt.Sprintf("%s: the number in the address of `then_fetch` is the one of a visit before", place))
		}
		numbers[made] = true
		differing := resultDifferences(place, result, call.Gets)
		tamago.endsACall(len(differing) == 0)
		differences = append(differences, differing...)
		if asked > askedBefore && tamago.endsTheConnectionAfter(asked) {
			tamago.endEveryConnection()
			time.Sleep(untilNoticed)
		}
	}
	return differences
}

func takeTheNumberOut(result []byte, gets any) ([]byte, string, bool) {
	var got any
	if err := json.Unmarshal(result, &got); err != nil {
		return result, "", false
	}
	step, _ := got.(map[string]any)
	next, _ := step["then_fetch"].(map[string]any)
	address, _ := next["url"].(string)
	listed, _ := gets.(map[string]any)
	listedNext, _ := listed["then_fetch"].(map[string]any)
	listedAddress, _ := listedNext["url"].(string)
	before, after, has := strings.Cut(listedAddress, aNewNumber)
	rest, starts := strings.CutPrefix(address, before)
	number, ends := strings.CutSuffix(rest, after)
	if !has || !starts || !ends {
		return result, "", false
	}
	next["url"] = listedAddress
	without, err := json.Marshal(got)
	return without, number, err == nil
}

func isAsJavaScriptWritesIt(text string) bool {
	number, err := strconv.ParseFloat(text, 64)
	if err != nil || number < 0 || number >= 1 {
		return false
	}
	if number > 0 && number < 1e-6 {
		return text == strings.Replace(strconv.FormatFloat(number, 'e', -1, 64), "e-0", "e-", 1)
	}
	return text == strconv.FormatFloat(number, 'f', -1, 64)
}

func resultDifferences(place string, result []byte, gets any) []string {
	var got any
	if err := json.Unmarshal(result, &got); err != nil {
		return []string{fmt.Sprintf("%s: the program prints a line that is not JSON: %s", place, short(string(result)))}
	}
	if reflect.DeepEqual(got, gets) {
		return nil
	}
	return []string{fmt.Sprintf("%s: hands back %s, and the case lists %s", place, short(got), short(gets))}
}

func (p *program) waited() (time.Duration, error) {
	err := p.look(p.seen, p.command.Process.Pid)
	return p.seen.total(), err
}

func (p *program) end() ([]string, time.Duration, error) {
	waited, err := p.waited()
	_ = p.stdin.Close()
	waitedWhenKilled := make(chan time.Duration, 1)
	killed := time.AfterFunc(longestEnding, func() {
		waited, _ := p.waited()
		waitedWhenKilled <- waited
		_ = syscall.Kill(-p.command.Process.Pid, syscall.SIGKILL)
	})
	var differences []string
	for result := range p.results {
		differences = append(differences, "the program prints one line too many: "+short(string(result)))
	}
	exit := p.command.Wait()
	if !killed.Stop() {
		return append(differences, "the program does not end after the last call"), <-waitedWhenKilled, err
	}
	if exit != nil {
		said := strings.TrimSpace(p.stderr.String())
		differences = append(differences, fmt.Sprintf("the program ends with %v: %s", exit, said[max(0, len(said)-500):]))
	}
	return differences, waited, err
}

func waitUntil(atMost time.Duration, holds func() bool) bool {
	for end := time.Now().Add(atMost); !holds(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

type elsewhere struct {
	listener net.Listener
	mu       sync.Mutex
	asked    []string
}

func startElsewhere() (*elsewhere, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	e := &elsewhere{listener: listener}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go e.refuse(conn)
		}
	}()
	return e, nil
}

func (e *elsewhere) address() string {
	return "http://" + e.listener.Addr().String()
}

func (e *elsewhere) refuse(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	line, _ := bufio.NewReader(conn).ReadString('\n')
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked = append(e.asked, strings.TrimSpace(line))
}

func (e *elsewhere) differences() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var differences []string
	for _, line := range e.asked {
		differences = append(differences, "opens a connection past Tamago: "+line)
	}
	return differences
}

func (e *elsewhere) stop() {
	_ = e.listener.Close()
}
