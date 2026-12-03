// Command aram-networkd hosts the ARAM virtual handset network.
package main

import (
	"log"
	"os"

	"github.com/mirusu400/aram-authd/networkd"
)

func main() {
	if err := networkd.Run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
