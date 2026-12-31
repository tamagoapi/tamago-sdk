package settings

import "time"

type Settings struct {
	Address            string
	TimeLimit          time.Duration
	TimeLimitOfReese84 time.Duration
	RulesEvery         time.Duration
}
