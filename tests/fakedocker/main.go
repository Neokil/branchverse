// Command fakedocker imitates the Docker CLI for tests. Behaviour is chosen by
// the project name:
//
//	*noimage*  pulling reports a missing image
//	*broken*   starting fails
//	*slowrm*   removing fails
//
// The images tagged "feature-login" and "edge" carry a revision label.
//
// Every call is appended to the file "calls.log" next to the executable,
// together with the environment variables it received.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func main() {
	args := os.Args[1:]
	record(args)

	project := ""
	if i := slices.Index(args, "--project-name"); i >= 0 && i+1 < len(args) {
		project = args[i+1]
	}
	has := func(word string) bool { return slices.Contains(args, word) }

	switch {
	case has("container") && has("inspect") && has("lonely"):
		fmt.Println(`{"bv-app-edge":{"IPAddress":"172.19.0.2"}}`)
	case has("container") && has("inspect"):
		fmt.Println(`{"bv-app-edge":{"IPAddress":"172.19.0.2","GlobalIPv6Address":"fd01::2"},` +
			`"front":{"IPAddress":"172.18.0.2","GlobalIPv6Address":"fd00::2"},` +
			`"none":{"IPAddress":"","GlobalIPv6Address":""}}`)
	case has("pull") && strings.Contains(project, "noimage"):
		fail("Error response from daemon: manifest unknown")
	case has("up") && strings.Contains(project, "broken"):
		fail("container " + project + "-web-1 is unhealthy")
	case has("down") && strings.Contains(project, "slowrm"):
		fail("daemon is busy")
	case has("logs"):
		fmt.Printf("web-1  | %s listening on :8080\n", project)
		fmt.Fprintln(os.Stderr, "web-1  | warning written to stderr")
	case has("image") && has("inspect"):
		fmt.Println(labels(args[len(args)-1]))
	case has("images"):
		fmt.Println("sha256:0123456789ab")
	case has("connect"):
		fail("endpoint with name branchverse already exists in network")
	case has("disconnect"):
		fail("container is not connected to the network")
	case has("volume") && has("ls"):
		fmt.Println(project + "leftover")
	}
}

// labels returns the labels of an image as JSON.
func labels(image string) string {
	revisions := map[string]string{
		"feature-login": "1111111aaaa", // the commit of the browser tests
		"edge":          "0000000ffff", // an older commit
	}
	_, tag, _ := strings.Cut(image, ":")
	if revision, ok := revisions[tag]; ok {
		return `{"org.opencontainers.image.revision":"` + revision + `"}`
	}
	return "null"
}

func record(args []string) {
	executable, err := os.Executable()
	if err != nil {
		fail(err.Error())
	}
	file, err := os.OpenFile(filepath.Join(filepath.Dir(executable), "calls.log"),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fail(err.Error())
	}
	var names []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		names = append(names, name)
	}
	slices.Sort(names)
	if _, err := fmt.Fprintf(file, "%s\tenv=%s\n", strings.Join(args, " "), strings.Join(names, ",")); err != nil {
		fail(err.Error())
	}
	if err := file.Close(); err != nil {
		fail(err.Error())
	}
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
