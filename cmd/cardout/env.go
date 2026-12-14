// Reading the environment: the optional .env file and comma-separated lists.

package main

import (
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// loadDotEnv sets each variable of the optional file that the environment does not already set,
// as godotenv.Load does, except cloneServerEnv: clone takes its server from --server or the
// process environment only, so a .env in whatever directory it runs in cannot redirect the token.
func loadDotEnv(file string) {
	env, err := godotenv.Read(file)
	if err != nil {
		return
	}
	for k, v := range env {
		if _, set := os.LookupEnv(k); set || k == cloneServerEnv {
			continue
		}
		_ = os.Setenv(k, v)
	}
}

// envList splits a comma-separated environment variable, dropping blanks.
func envList(name string) []string {
	var out []string
	for _, v := range strings.Split(os.Getenv(name), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
