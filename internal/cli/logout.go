package cli

import "fmt"

// logout removes the key from this computer. The key itself still works:
// only the Keys page revokes it.
func logout(args []string, env Env) int {
	set := flags(env, "logout", "logout")
	if !parse(env, set, args) {
		return ExitUsage
	}
	_, account, err := origin(env)
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole logout:", err)
		return ExitUsage
	}

	removed, err := env.Store(account).Delete()
	if err != nil {
		fmt.Fprintln(env.Stderr, "petiole logout: the key could not be removed:", err)
		return ExitFailed
	}
	if !removed {
		fmt.Fprintln(env.Stdout, "No key was kept on this computer.")
		return ExitOK
	}
	fmt.Fprintln(env.Stdout, "Signed out: the key is removed from this computer.")
	fmt.Fprintln(env.Stdout, "It still works anywhere else it is kept. To end it, revoke it at "+KeysPage+".")

	return ExitOK
}
