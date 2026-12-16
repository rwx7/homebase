package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/rwx7/homebase/pkg/cypher"
	"github.com/rwx7/homebase/pkg/util"
)

const (
	// HomebaseTOMLBase is the base name for the homebase.toml file.
	HomebaseTOMLBase     = "homebase.toml"
	DefaultTemplatizeExt = ".j2"

	// DefaultGeneratedDir is the repo-relative dir for generated scripts.
	DefaultGeneratedDir = ".generated"

	// DefaultFilePriority is the fallback slot for a module file that has no
	// [priority] entry in its module's _apply.toml.
	DefaultFilePriority = 99
)

type HomebaseTOML struct {
	// path and plainRepoSecret are runtime state, not file content. They carry
	// json:"-" as well: the toml tag does nothing for encoding/json, so a struct
	// tag is the only durable guard against a secret reaching a JSON dump
	// (`homebase info` used to print the encrypted secret for exactly this reason).
	path            string `toml:"-" json:"-"`
	plainRepoSecret string `toml:"-" json:"-"`

	// Version is the version of the configuration file
	Version string `toml:"version"`
	// ShellTemplatesDir is the path to the shell directory
	ShellTemplatesDir string `toml:"shell_templates_dir"`
	// Shells are the shell template dirs a run builds apply and load output for,
	// in generation order; ALL stands for every shell homebase has templates for.
	// The shell whose dialect runs the module apply pass is --shell, else the
	// first entry of this list; see Configuration.DialectShell.
	Shells []string `toml:"shells"`
	// DefaultShell is the shell to build for when --shell and Shells both say
	// nothing. Empty means the code floor (config.FallbackShellName).
	DefaultShell string `toml:"default_shell"`
	// FollowSymlinks determines whether to follow symlinks
	FollowSymlinks bool `toml:"follow_symlinks"`
	// Encrypted secret, unlocked by user passphrase, to encrypt/decrypt files.
	// Never marshals to JSON: it is the key material behind `homebase crypt`.
	Secret string `toml:"secret" json:"-"`
	// DiffCommand command format to use for diffing files
	DiffCommand string `toml:"diff_cmd" default:"git diff --no-index --color {{ .file1 }} {{ .file2 }}"`
	// TemplatizeExt is the extension for templates.
	TemplatizeExt string `toml:"templatize_ext"`
	// TemplateRenderers maps template file extensions to an external command
	// template used to render them. The command may contain {{SOURCE}} and
	// {{TARGET}}, replaced with the absolute source and target paths.
	TemplateRenderers map[string]string `toml:"template_renderers"`
	// GeneratedDir is where homebase writes generated shell scripts.
	GeneratedDir string `toml:"generated_dir"`
	// DefaultFilePriority is the slot for module files with no [priority] entry.
	DefaultFilePriority int `toml:"default_file_priority"`
}

// NewHomebaseTOML reads the homebase.toml from user's repo directory.
func NewHomebaseTOML(repoDir string) (*HomebaseTOML, error) {
	var homebase HomebaseTOML
	homebase.TemplatizeExt = DefaultTemplatizeExt
	homebase.GeneratedDir = DefaultGeneratedDir
	// seeded before the unmarshal so an explicit 0 means "earliest", not "unset"
	homebase.DefaultFilePriority = DefaultFilePriority
	path := filepath.Join(repoDir, HomebaseTOMLBase)
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	err = toml.Unmarshal(b, &homebase)
	if err != nil {
		return nil, err
	}
	// shells = [] is a question with no answer. Naming no shell is not the claim
	// that naming every shell makes, and a stray comma must not quietly change
	// which output a run writes.
	if homebase.Shells != nil && len(homebase.Shells) == 0 {
		return nil, fmt.Errorf("parsing %s: shells is empty; list the shell dirs to build output for, or write %s for every shell homebase has templates for", path, AllShells)
	}

	// The repo's own shell keys get the shape checks a module's get, because what
	// they decide is bigger: an entry here is not one module loading in the wrong
	// shell, it is the name every run resolves its dialect from. Unchecked, a blank
	// entry walks all the way to the filesystem and dies as a path with nothing in
	// it -- open _assets/shell_templates/shell.toml.
	if err := validateConfigShells(path, homebase.Shells); err != nil {
		return nil, err
	}
	if err := validateConfigShellName(path, "default_shell", homebase.DefaultShell); err != nil {
		return nil, err
	}

	// Extra keys still load (SPEC §5.1), but they get named: a dropped key that is
	// never mentioned is how a renamed setting survives as decoration.
	warnUnknownKeys(path, b, shapeOf(homebase))

	homebase.path = path
	return &homebase, nil
}

func (ht *HomebaseTOML) Save() error {
	b, err := toml.Marshal(ht)
	if err != nil {
		return err
	}
	return os.WriteFile(ht.path, b, 0o644)
}

// GetSecret gets the encrypted secret from the configuration file.
func (ht *HomebaseTOML) GetSecret() (string, error) {
	if ht.Secret == "" {
		return "", nil
	}
	b, err := base64.URLEncoding.DecodeString(ht.Secret)
	if err != nil {
		return "", err
	}

	return string(b), nil
}

func (ht *HomebaseTOML) SetSecret(secret string) {
	if secret == "" {
		return
	}
	ht.Secret = base64.URLEncoding.EncodeToString([]byte(secret))
}

// GetSecretInteractive gets a plain secret, asking the user for passphrase
// as needed.
func (ht *HomebaseTOML) GetPlainSecretInteractive() (string, error) {
	if ht.plainRepoSecret != "" {
		return ht.plainRepoSecret, nil
	}

	cypherSecret, err := ht.GetSecret()
	if err != nil {
		return "", err
	}

	if cypherSecret == "" {
		err = ht.SetSecretInteractive()
		if err != nil {
			return "", err
		}
		cypherSecret, err = ht.GetSecret()
		if err != nil {
			return "", err
		}
	}

	passphrase, err := util.PromptSecret("Enter repo passphrase: ")
	if err != nil {
		return "", err
	}
	passphrase = cleanPassphrase(passphrase)

	// decrypt repo secret
	var out bytes.Buffer
	err = cypher.DecryptByPassphrase(passphrase, strings.NewReader(cypherSecret), &out)
	if err != nil {
		msg := err.Error()
		if msg == "no identity matched any of the recipients" {
			msg = "passphrase incorrect"
		}
		return "", errors.New(msg)
	}
	ht.plainRepoSecret = out.String()

	return ht.plainRepoSecret, nil
}

const secretLength = 32

// SetSecretInteractive sets the random secret for the repository, asking user for
// passphrase as needed. The secret is a random string that is encrypted with
// the user's passphrase. User can change his passphrase without changing the
// repository passphrase.
func (ht *HomebaseTOML) SetSecretInteractive() error {
	repoSecret, err := ht.GetSecret()
	if err != nil {
		return err
	}

	if repoSecret != "" {
		return ht.changeRepoSecretInteractive(repoSecret)
	}

	randomPassphrase, err := util.GenerateRandomStringURLSafe(secretLength)
	if err != nil {
		return err
	}

	// get the new passphrase
	newUserPass, err := ht.getNewPassphrase("Enter repo passphrase (song lyric, quote): ")
	if err != nil {
		return err
	}

	if len(strings.TrimSpace(newUserPass)) == 0 {
		return ErrPassphraseNotSet
	}

	if len(newUserPass) < minPassphraseLength {
		return fmt.Errorf("passphrase not set, must be at least %d characters long", minPassphraseLength)
	}

	// encrypt repo secret with new passphrase
	var out bytes.Buffer
	err = cypher.EncryptByPassphrase(newUserPass, strings.NewReader(randomPassphrase), &out)
	if err != nil {
		return err
	}

	// store encrypted repo secret
	ht.SetSecret(out.String())
	err = ht.Save()
	if err != nil {
		return err
	}

	// save user passphrase for session
	ht.plainRepoSecret = randomPassphrase

	fmt.Println("OK passphrase set")
	return nil
}

// ErrCancelled reports that the user cancelled an interactive prompt (enter at
// the current-passphrase prompt). It used to be an os.Exit(1) inside this
// package, which skipped deferred cleanup -- the repo lock and, in tests, temp
// directory teardown -- and left no message (SPEC §12, Quirks).
var ErrCancelled = errors.New("passphrase entry cancelled")

// ErrPassphraseNotSet reports an empty response at the *new* passphrase prompt,
// which is not a cancel: the caller asked to set a passphrase and typed nothing.
var ErrPassphraseNotSet = errors.New("passphrase not set")

const minPassphraseLength = 16

func (ht *HomebaseTOML) changeRepoSecretInteractive(secret string) error {
	var bufPlaintext bytes.Buffer
	userPass, err := util.PromptSecret("Passphrase already set, enter current passphrase (press enter to cancel): ")
	if err != nil {
		return err
	}

	userPass = cleanPassphrase(userPass)
	if len(userPass) == 0 {
		return ErrCancelled
	}

	// ensure the passphrase is correct by decrypting the current passphrase
	err = cypher.DecryptByPassphrase(userPass, strings.NewReader(secret), &bufPlaintext)
	if err != nil {
		return fmt.Errorf("passphrase incorrect")
	}

	// visual spacer
	fmt.Println("")

	// get the new passphrase
	newUserPass, err := ht.getNewPassphrase("Enter new repo passphrase (song lyric, quote): ")
	if err != nil {
		return err
	}

	// encrypt repo secret with new passphrase
	var out bytes.Buffer
	err = cypher.EncryptByPassphrase(newUserPass, &bufPlaintext, &out)
	if err != nil {
		return err
	}

	// store encrypted repo secret
	ht.SetSecret(out.String())
	err = ht.Save()
	if err != nil {
		return err
	}
	ht.plainRepoSecret = bufPlaintext.String()
	fmt.Println("OK passphrase changed")
	return nil
}

func (ht *HomebaseTOML) getNewPassphrase(prompt string) (string, error) {
	passphrase, err := util.PromptSecret(prompt)
	if err != nil {
		return "", err
	}
	passphrase = cleanPassphrase(passphrase)

	if len(passphrase) < minPassphraseLength {
		return "", fmt.Errorf("passphrase must be at least %d characters long, whitespace removed", minPassphraseLength)
	}
	confirm, err := util.PromptSecret("Confirm passphrase: ")
	if err != nil {
		return "", err
	}
	confirm = cleanPassphrase(confirm)

	if passphrase != confirm {
		return "", fmt.Errorf("passphrases do not match")
	}
	fmt.Print("\nIMPORTANT: store your passphrase in a secure place, it is not stored in the repo!\n\n")
	return passphrase, nil
}
