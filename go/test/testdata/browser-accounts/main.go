// Seed a non-leader governor on the Chromium suite's stopped disposable copy.
// Passwords arrive on stdin. Only independent account verifiers go to stdout.
package main

import (
	"encoding/json"
	"log"
	"os"

	"github.com/phreddrick/GB/go/internal/db"
	"golang.org/x/crypto/bcrypt"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func verifier(secret string) string {
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
	check(err)
	return string(hash)
}
func main() {
	var secrets struct{ Governor, Member, Newcomer string }
	check(json.NewDecoder(os.Stdin).Decode(&secrets))
	_, err := os.Stat("browser-accounts.db")
	check(err)
	store, err := db.Open("browser-accounts.db")
	check(err)
	race, err := store.GetRace(2)
	check(err)
	if race == nil || race.Name != "Vesper" || race.God || race.Governor[1].Active {
		log.Fatal("unexpected disposable player")
	}
	race.Governors = 1
	race.Governor[1] = race.Governor[0]
	race.Governor[1].Name = "Deputy"
	race.Governor[1].Password = verifier(secrets.Governor)
	check(store.PutRace(race))
	check(store.Close())
	check(json.NewEncoder(os.Stdout).Encode([]string{verifier(secrets.Member), verifier(secrets.Newcomer)}))
}
