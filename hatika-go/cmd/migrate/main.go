// Command migrate applies the embedded SQL migrations: up, down (one step) or status.
package main

import (
	"fmt"
	"os"

	"hatika-go/internal/config"
	"hatika-go/internal/infrastructure/postgres"
)

func main() {
	command := "up"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	url, err := config.DatabaseURL()
	if err == nil {
		var status string
		if status, err = postgres.Migrate(url, command); err == nil {
			fmt.Println(status)
			return
		}
	}
	fmt.Fprintln(os.Stderr, "migrate:", err)
	os.Exit(1)
}
