package cmd

import "testing"

func TestFirstSubcommandSkipsFlags(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"use", "~/x"}, "use"},
		{[]string{"--debug", "apply"}, "apply"},
		{[]string{"--shell", "zsh", "use"}, "use"},
		{[]string{"--templates-dir=/t", "init"}, "init"},
	}
	for _, c := range cases {
		if got := firstSubcommand(c.args); got != c.want {
			t.Errorf("firstSubcommand(%v) = %q, want %q", c.args, got, c.want)
		}
	}
}
