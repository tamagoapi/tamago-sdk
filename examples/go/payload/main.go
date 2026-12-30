package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	tamagoapi "github.com/tamagoapi/tamago-sdk/go"
)

func main() {
	tamago := tamagoapi.NewTamago(os.Getenv("TAMAGO_API_KEY"))

	answer, err := tamago.Sensor(context.Background(), tamagoapi.SensorRequest{
		PageURL:         "https://www.example.com/",
		UserAgent:       "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
		Abck:            "the value of the cookie _abck",
		BmSz:            "the value of the cookie bm_sz",
		IP:              "203.0.113.7",
		ScriptURL:       "https://www.example.com/made-up/script.js",
		Script:          "the whole script, as the site served it",
		PageInputs:      "11,-17,18,20,97,197,24;",
		PageInputsLater: "11,-17,18,20,97,197,24;",
	})

	var notAllowed *tamagoapi.SiteNotOnAllowList
	if errors.As(err, &notAllowed) {
		log.Fatal("Put the site on your allow list first.")
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer.Payload)
}
