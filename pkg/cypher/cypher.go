package cypher

import (
	"io"

	"filippo.io/age"
)

func EncryptByPassphrase(passphrase string, in io.Reader, out io.Writer) error {
	r, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	return encrypt([]age.Recipient{r}, in, out)
}

func encrypt(recipients []age.Recipient, in io.Reader, out io.Writer) error {
	w, err := age.Encrypt(out, recipients...)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, in); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return nil
}

func DecryptByPassphrase(passphrase string, in io.Reader, out io.Writer) error {
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return err
	}

	identities := []age.Identity{identity}
	return decrypt(identities, in, out)
}

func decrypt(identities []age.Identity, in io.Reader, out io.Writer) error {
	r, err := age.Decrypt(in, identities...)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		return err
	}
	return nil
}

const EncryptExt = ".age"
