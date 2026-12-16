package cmd

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/rwx7/homebase/pkg/config"
	"github.com/rwx7/homebase/pkg/cypher"
	"github.com/rwx7/homebase/pkg/util"
	"github.com/spf13/cobra"
)

type cryptCmd struct {
	*cobra.Command
	config *config.Configuration
	flags  struct {
		isDecrypt bool
		isDiff    bool
	}
}

func newCryptCmd(parent *cobra.Command, cfg *config.Configuration) error {
	cc := &cryptCmd{config: cfg}

	example := fmt.Sprintf(`  # Encrypt your private key (in ssh module)
  ende $%s/ssh/config/id_edd2519

  # Re-encrypt is the same command
  ende $%s/ssh/config/id_edd2519`, cfg.HomebaseVar, cfg.HomebaseVar)

	cmd := &cobra.Command{
		Use:     "crypt",
		Short:   "Encrypts a module file in place, adding it to the module's .gitignore when necessary",
		Example: example,
		Args:    cobra.ExactArgs(1),
		RunE:    cc.runE,
	}

	cmd.Flags().BoolVarP(&cc.flags.isDecrypt, "decrypt", "d", false, "decrypt the file to stdout")
	cmd.Flags().BoolVar(&cc.flags.isDiff, "diff", false, "diff encrypted and plain file")
	parent.AddCommand(cmd)
	return nil
}

func (cc *cryptCmd) runE(cmd *cobra.Command, args []string) error {
	fileInfo, err := newModuleFileInfo(cc.config, args[0])
	if err != nil {
		return err
	}

	if cc.flags.isDecrypt {
		return cc.decrypt(fileInfo)
	}

	if cc.flags.isDiff {
		return cc.diff(fileInfo)
	}

	return cc.encrypt(fileInfo)
}

func (cc *cryptCmd) encrypt(fileInfo *ModuleFileInfo) error {
	original, err := os.Open(fileInfo.AbsPath)
	if err != nil {
		return err
	}
	defer original.Close()

	encryptedFilename := filepath.Join(filepath.Dir(fileInfo.AbsPath), filepath.Base(fileInfo.AbsPath)+cypher.EncryptExt)

	if util.ExistsFile(encryptedFilename) {
		rel, err := filepath.Rel(cc.config.RepoDir, encryptedFilename)
		if err != nil {
			return err
		}
		prompt := fmt.Sprintf("Encrypted %s file already exists. To overwrite", rel)
		err = util.PromptCaptcha(prompt)
		if err != nil {
			return err
		}
	}

	secret, err := cc.config.HomebaseTOML.GetPlainSecretInteractive()
	if err != nil {
		return err
	}

	encrypted, err := os.OpenFile(encryptedFilename, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer encrypted.Close()

	// encrypt the file
	err = cypher.EncryptByPassphrase(secret, original, encrypted)
	if err != nil {
		return err
	}

	// add the encrypted file to .gitignore
	added, err := ensureLineInFile(filepath.Join(fileInfo.Dir, ".gitignore"), fileInfo.RestPath)
	if err == nil && added {
		fmt.Println("Added to .gitignore:", fileInfo.RestPath)
	}

	return nil
}

// ensureDirectiveInApplyScript adds the apply directive to a module's apply
// script, the one place that asks the config for the role file name instead of
// the filesystem: the file is being written, so its name is not a guess. The
// old glob (`apply*.sh`) never matched a prefixed repo's `_apply.sh`, so the
// directive was silently never added there.
func ensureDirectiveInApplyScript(cfg *config.Configuration, moduleDir string) error {
	applyScript := filepath.Join(moduleDir, cfg.ShellTOML.Spec(config.ApplyRole).Out)
	if !util.Exists(applyScript) {
		return nil
	}

	_, err := ensureLineInFile(applyScript, "homebase apply --toml .")
	return err
}

func (cc *cryptCmd) decrypt(fileInfo *ModuleFileInfo) error {
	secret, err := cc.config.HomebaseTOML.GetPlainSecretInteractive()
	if err != nil {
		return err
	}

	encryptedFilename := fileInfo.AbsPath
	restPath := fileInfo.RestPath
	if filepath.Ext(encryptedFilename) != cypher.EncryptExt {
		encryptedFilename = fileInfo.AbsPath + cypher.EncryptExt
		restPath = fileInfo.RestPath + cypher.EncryptExt
	}

	encryptedFile, err := os.Open(encryptedFilename)
	if err != nil {
		return err
	}
	defer encryptedFile.Close()

	var buf bytes.Buffer

	// decrypt the file
	err = cypher.DecryptByPassphrase(secret, encryptedFile, &buf)
	if err != nil {
		return err
	}

	hdr := fmt.Sprintf("\n%s/%s decrypted:\n", fileInfo.Name, restPath)
	fmt.Print(hdr)
	fmt.Println(strings.Repeat("-", len(strings.TrimSpace(hdr))))
	fmt.Println(buf.String())
	return nil
}

func (cc *cryptCmd) diff(fileInfo *ModuleFileInfo) error {
	// ensure plain and cypher file exists
	var encryptedFilename, plainFilename string

	if filepath.Ext(fileInfo.AbsPath) == cypher.EncryptExt {
		encryptedFilename = fileInfo.AbsPath
		plainFilename = strings.TrimSuffix(fileInfo.AbsPath, cypher.EncryptExt)
	} else {
		encryptedFilename = fileInfo.AbsPath + cypher.EncryptExt
		plainFilename = fileInfo.AbsPath
	}

	if !util.ExistsFile(encryptedFilename) {
		return fmt.Errorf("encrypted file does not exist: %s", encryptedFilename)
	}

	if !util.ExistsFile(plainFilename) {
		return fmt.Errorf("plain file does not exist: %s", plainFilename)
	}

	diffCmd := cc.config.HomebaseTOML.DiffCommand
	if diffCmd == "" {
		return fmt.Errorf("diff_cmd not set in homebase.toml")
	}

	secret, err := cc.config.HomebaseTOML.GetPlainSecretInteractive()
	if err != nil {
		return err
	}

	encryptedFile, err := os.Open(encryptedFilename)
	if err != nil {
		return err
	}
	defer encryptedFile.Close()

	// create temporary file
	tempFile, err := os.CreateTemp("", "homebase_crypt_diff_")
	if err != nil {
		log.Fatal(err)
	}
	defer tempFile.Close()
	defer os.Remove(tempFile.Name())

	err = cypher.DecryptByPassphrase(secret, encryptedFile, tempFile)
	if err != nil {
		return err
	}

	// the diff_cmd default carries {{ .file1 }}/{{ .file2}} placeholders;
	// both spacing forms of Go template syntax are accepted
	cmd := strings.NewReplacer(
		"{{ .file1 }}", tempFile.Name(),
		"{{.file1}}", tempFile.Name(),
		"{{ .file2 }}", plainFilename,
		"{{.file2}}", plainFilename,
	).Replace(diffCmd)

	fmt.Printf("\nDiffing %s (decrypted) vs %s\n", filepath.Base(encryptedFilename), filepath.Base(plainFilename))
	err = RunShellStringInteractive(cc.config, cmd)
	if err == nil {
		fmt.Println("\nOK Files are identical")
	}
	return nil
}

// ensure line exists in file, returns true if line was added, false if it existed
func ensureLineInFile(filename, line string) (bool, error) {
	b, err := os.ReadFile(filename)
	if err != nil {
		if !os.IsNotExist(err) {
			return false, err
		}
		b = nil
	}

	content := string(b)
	for _, existing := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		if existing == line {
			return false, nil
		}
	}

	// append the line, keeping entries newline separated
	var sb strings.Builder
	sb.WriteString(content)
	if content != "" && !strings.HasSuffix(content, "\n") {
		sb.WriteString("\n")
	}
	sb.WriteString(line)
	sb.WriteString("\n")

	if err := os.WriteFile(filename, []byte(sb.String()), 0o644); err != nil {
		return false, err
	}

	return true, nil
}

// ModuleFileInfo contains the module name, abs path to module and rest of the path
type ModuleFileInfo struct {
	// Name is the name of the module
	Name string
	// Dir is the absolute path to module directory
	Dir string
	// RestPath is the rest of the path after path parsing
	RestPath string
	// AbsPath is the absolute path of the file
	AbsPath string
}

func newModuleFileInfo(cfg *config.Configuration, path string) (*ModuleFileInfo, error) {
	var err error

	absPath := path
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}

		// check if it is a symlink and convert to real path
		wd, err = filepath.EvalSymlinks(wd)
		if err != nil {
			return nil, err
		}

		absPath = filepath.Join(wd, path)
	}

	rel, err := filepath.Rel(cfg.RepoDir, absPath)
	if err != nil {
		return nil, err
	}

	if strings.HasPrefix(rel, "..") || strings.HasPrefix(rel, ".") {
		return nil, fmt.Errorf("path must be in a repo module dir: %s", path)
	}

	parts := strings.Split(rel, string(filepath.Separator))
	if !util.ExistsDir(filepath.Join(cfg.RepoDir, parts[0])) {
		return nil, fmt.Errorf("repo path is not in a module dir: %s", path)
	}

	if util.ExistsDir(absPath) {
		return nil, fmt.Errorf("path is a directory, must be a file: %s", path)
	}

	// split the path into module name, abs path to module and rest of the path
	paths := strings.Split(rel, string(filepath.Separator))
	if len(paths) < 1 {
		return nil, fmt.Errorf("invalid module path: %s", path)
	}

	name := paths[0]

	rest := ""
	if len(paths) > 1 {
		rest = filepath.Join(paths[1:]...)
	}

	return &ModuleFileInfo{
		Name:     name,
		AbsPath:  absPath,
		Dir:      filepath.Join(cfg.RepoDir, name),
		RestPath: rest,
	}, nil
}
