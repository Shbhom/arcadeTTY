package main

import (
	"log"
	"os"

	"github.com/shubhom/arcadeTTY/internal/arcade"
)

func main() {
	if err := arcade.Run(); err != nil {
		log.Printf("[server] fatal error: %v", err)
		os.Exit(1)
	}
}
