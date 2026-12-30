package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type call struct {
	Calls string         `json:"calls"`
	With  map[string]any `json:"with"`
}

func main() {
	wrong := ""
	if len(os.Args) > 1 {
		wrong = os.Args[1]
	}
	lines := bufio.NewScanner(os.Stdin)
	lines.Buffer(nil, 1<<20)
	results := json.NewEncoder(os.Stdout)
	_ = results.Encode(map[string]any{"ready": true})
	var tamago *Tamago
	var visit *Visit
	for lines.Scan() {
		var c call
		if err := json.Unmarshal(lines.Bytes(), &c); err != nil {
			fail(err)
		}
		if c.Calls == "Tamago" {
			tamago = newTamago(c.With, wrong)
			_ = results.Encode(map[string]any{})
			continue
		}
		result, failure := makeCall(tamago, &visit, c)
		if failure != nil {
			result = failure
		}
		if err := results.Encode(result); err != nil {
			fail(err)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func makeCall(tamago *Tamago, visit **Visit, c call) (any, Failure) {
	switch c.Calls {
	case "sensor":
		return tamago.sensor(c.With)
	case "reese84":
		return tamago.reese84(c.With)
	case "utmvc":
		return tamago.utmvc(c.With)
	case "preload":
		return tamago.preload(c.With)
	case "usage":
		return tamago.usage()
	case "page_parsing_rules":
		return tamago.pageParsingRules()
	case "start_visit":
		started, step, failure := tamago.startVisit(c.With)
		*visit = started
		return step, failure
	case "script_fetched":
		return (*visit).scriptFetched(c.With["script"].(string), c.With["cookies"])
	case "payload_sent":
		return (*visit).payloadSent(c.With)
	}
	fail(fmt.Errorf("the stand-in does not know the call %s", c.Calls))
	return nil, nil
}

func seconds(value any) time.Duration {
	number, _ := value.(float64)
	return time.Duration(number * float64(time.Second))
}
