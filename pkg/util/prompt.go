package util

import (
	"fmt"
	"syscall"

	"golang.org/x/term"
)

// PromptSecret reads a value from the terminal with no echo. The prompt is ephemeral.
func PromptSecret(prompt string) (string, error) {
	fmt.Print(prompt)
	b, err := term.ReadPassword(syscall.Stdin)
	if err != nil {
		return "", err
	}
	fmt.Println()
	return string(b), nil
}

// PromptString prompts the user for a string.
func PromptString(prompt string) (string, error) {
	fmt.Print(prompt)
	var answer string
	_, err := fmt.Scanln(&answer)
	if err != nil {
		return "", err
	}
	return answer, nil
}

func PromptCaptcha(prefix string) error {
	captcha, err := GenerateRandomReadableString(4)
	if err != nil {
		return err
	}

	prompt := fmt.Sprintf("%s, enter %s: ", prefix, captcha)
	answer, err := PromptString(prompt)
	if err != nil {
		return err
	}

	if answer != captcha {
		return fmt.Errorf("captcha failed")
	}

	return nil
}
