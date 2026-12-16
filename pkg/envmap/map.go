package envmap

import (
	"os"
	"strings"
)

const separator = "="

type EnvMap map[string]string

// ToEnv converts a map of environment variables to a slice
// of key=value strings
func (e EnvMap) ToEnv() []string {
	var env []string
	for k, v := range e {
		env = append(env, k+separator+v)
	}
	return env
}

// ToMap converts a slice of environment variables to a map
// of environment variables
func FromEnviron() EnvMap {
	m := make(map[string]string)

	for _, e := range os.Environ() {
		kv := strings.SplitN(e, separator, 2)
		if len(kv) == 2 {
			m[kv[0]] = kv[1]
		}
	}
	return m
}
