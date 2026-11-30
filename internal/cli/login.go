package cli

import (
	"bufio"
	"context"
	"fmt"
	"strings"
)

// login asks for a key, checks it with one call and keeps it. A key the
// API does not accept is not kept.
func login(ctx context.Context, args []string, env Env) int {
	set := flags(env, "login", "login [--with-key]")
	withKey := set.Bool("with-key", false, "read the key from standard input instead of asking for it")
	if !parse(env, set, args) {
		return ExitUsage
	}
	base, account, err := origin(env)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole login:", err)
		return ExitUsage
	}

	var key string
	switch {
	case *withKey || env.ReadSecret == nil:
		// A line of standard input, as `petiole login --with-key < key.txt`.
		// Without --with-key a person may be waiting at a window that is no
		// terminal to the command, such as Git Bash on Windows: ask, rather
		// than wait in silence.
		if !*withKey {
			fmt.Fprintln(env.Stderr, "Make an API key at "+KeysPage+", paste it here and press Enter.")
			fmt.Fprintln(env.Stderr, "It will show as you paste it: standard input is not a terminal here.")
		}
		line, err := bufio.NewReader(env.Stdin).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(env.Stderr, "petiole login: no key on standard input. Make one at "+KeysPage+".")
			return ExitFailed
		}
		key = line
	default:
		fmt.Fprintln(env.Stdout, "Make an API key at "+KeysPage+" and paste it here.")
		typed, err := env.ReadSecret("API key (it is not shown): ")
		if err != nil {
			fmt.Fprintln(env.Stderr, "petiole login: the key could not be read:", err)
			return ExitFailed
		}
		key = typed
	}
	key = strings.TrimSpace(key)
	if key == "" {
		fmt.Fprintln(env.Stderr, "petiole login: no key was given.")
		return ExitFailed
	}
	if !strings.HasPrefix(key, "ptl_") || strings.ContainsAny(key, " \t\r\n") {
		fmt.Fprintln(env.Stderr, "petiole login: that is not a Petiole API key. One starts with ptl_live_.")
		return ExitFailed
	}

	workflows, err := env.Client(base, key).Workflows(ctx)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole login:", explain(err, base))
		if strings.HasPrefix(key, "ptl_test_") {
			fmt.Fprintln(env.Stderr, "A ptl_test_ key is not production's: use one that starts with ptl_live_.")
		}
		fmt.Fprintln(env.Stderr, "Nothing was kept.")
		return ExitFailed
	}

	source, err := env.Store(account).Set(key)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole login: the key works, and could not be kept on this computer:", err)
		return ExitFailed
	}
	fmt.Fprintf(env.Stdout, "Signed in with %s, %s.\n", Mask(key), source.Words())
	fmt.Fprintln(env.Stdout, workflowWords(len(workflows)))
	for _, workflow := range workflows {
		fmt.Fprintf(env.Stdout, "  %s\n", workflow.ID)
	}

	return ExitOK
}

func workflowWords(count int) string {
	switch count {
	case 0:
		return "This key may use no workflow yet."
	case 1:
		return "This key may use 1 workflow:"
	default:
		return fmt.Sprintf("This key may use %d workflows:", count)
	}
}
