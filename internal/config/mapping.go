package config

import (
	"fmt"
	"strings"
)

func (c *Config) validateInputMappings() error {
	if err := validateDisallowedInputMapping(c.File, "context", c.Context); err != nil {
		return err
	}
	if err := validateImageMappings(c.Image, c.File, "image"); err != nil {
		return err
	}
	if err := validateDisallowedInputMapping(c.File, "model", c.Model); err != nil {
		return err
	}
	if err := validateDeadLetterMappings(c.DeadLetter, c.File, "deadLetter"); err != nil {
		return err
	}
	if err := validateRepoMappings(c.Repos, c.File); err != nil {
		return err
	}
	if err := validateSecretMappings(c.Secrets, c.File, "secrets"); err != nil {
		return err
	}

	for _, pattern := range workflowPatterns(c.Workflows) {
		workflow := c.Workflows[pattern]
		if workflow == nil {
			continue
		}
		if err := validateDisallowedInputMapping(c.File, fmt.Sprintf("workflows.%s", pattern), pattern); err != nil {
			return err
		}
		if err := validateDisallowedInputMapping(c.File, fmt.Sprintf("workflows.%s.name", pattern), workflow.Name); err != nil {
			return err
		}
		if err := validateWorkflowInputMappings(c.File, pattern, workflow); err != nil {
			return err
		}
	}

	return nil
}

func validateWorkflowInputMappings(file, pattern string, workflow *Workflow) error {
	field := func(name string) string {
		return fmt.Sprintf("workflows.%s.%s", pattern, name)
	}

	for index, subject := range workflow.Subjects {
		if err := validateDisallowedInputMapping(file, fmt.Sprintf("%s[%d]", field("subjects"), index), subject); err != nil {
			return err
		}
	}
	if err := validateImageMappings(workflow.Image, file, field("image")); err != nil {
		return err
	}
	if err := validateDisallowedInputMapping(file, field("model"), workflow.Model); err != nil {
		return err
	}
	if err := validateDeadLetterMappings(workflow.DeadLetter, file, field("deadLetter")); err != nil {
		return err
	}
	if workflow.Mutex != nil {
		if err := validateDisallowedInputMapping(file, field("mutex"), *workflow.Mutex); err != nil {
			return err
		}
	}
	if err := validateSecretMappings(workflow.Secrets, file, field("secrets")); err != nil {
		return err
	}

	if err := validateAllowedInputMapping(file, field("prompt"), workflow.Prompt); err != nil {
		return err
	}
	for index, value := range workflow.Command {
		if err := validateAllowedInputMapping(file, fmt.Sprintf("%s[%d]", field("command"), index), value); err != nil {
			return err
		}
	}
	for index, value := range workflow.Args {
		if err := validateAllowedInputMapping(file, fmt.Sprintf("%s[%d]", field("args"), index), value); err != nil {
			return err
		}
	}
	for index, output := range workflow.Out {
		if err := validateOutputInputMappings(file, fmt.Sprintf("%s[%d]", field("out"), index), output); err != nil {
			return err
		}
	}

	return nil
}

func validateOutputInputMappings(file, field string, output Output) error {
	subjectField := field + ".subject"
	if output.stringForm {
		subjectField = field
	}
	if err := validateDisallowedInputMapping(file, subjectField, output.Subject); err != nil {
		return err
	}
	if err := validateDisallowedInputMapping(file, field+".env", output.Env); err != nil {
		return err
	}
	if err := validateDisallowedInputMapping(file, field+".file", output.File); err != nil {
		return err
	}
	return validateAllowedInputMapping(file, field+".default", output.Default)
}

func validateImageMappings(image *Image, file, field string) error {
	if image == nil {
		return nil
	}
	if err := validateDisallowedInputMapping(file, field+".repository", image.Repository); err != nil {
		return err
	}
	return validateDisallowedInputMapping(file, field+".tag", image.Tag)
}

func validateDeadLetterMappings(deadLetter *DeadLetter, file, field string) error {
	if deadLetter == nil {
		return nil
	}
	return validateDisallowedInputMapping(file, field+".subject", deadLetter.Subject)
}

func validateRepoMappings(repos []Repo, file string) error {
	for index, repo := range repos {
		field := fmt.Sprintf("repos[%d]", index)
		if err := validateDisallowedInputMapping(file, field+".uri", repo.URI); err != nil {
			return err
		}
		if err := validateDisallowedInputMapping(file, field+".dir", repo.Dir); err != nil {
			return err
		}
	}
	return nil
}

func validateSecretMappings(secrets []Secret, file, prefix string) error {
	for index, secret := range secrets {
		field := fmt.Sprintf("%s[%d]", prefix, index)
		if err := validateSecretMapping(file, field, "name", secret.Name); err != nil {
			return err
		}
		if err := validateSecretMapping(file, field, "destFile", secret.DestFile); err != nil {
			return err
		}
		if err := validateSecretMapping(file, field, "destDir", secret.DestDir); err != nil {
			return err
		}
	}
	return nil
}

func validateSecretMapping(file, field, name, value string) error {
	mappings := inputMappings(value)
	if len(mappings) == 0 {
		return nil
	}
	return &Error{
		File:    file,
		Field:   field,
		Message: fmt.Sprintf("%s uses input mapping {{%s}}", name, mappings[0]),
	}
}

func validateDisallowedInputMapping(file, field, value string) error {
	mappings := inputMappings(value)
	if len(mappings) == 0 {
		return nil
	}
	return &Error{
		File:    file,
		Field:   field,
		Message: fmt.Sprintf("input mapping {{%s}} is not allowed", mappings[0]),
	}
}

func validateAllowedInputMapping(file, field, value string) error {
	for _, mapping := range inputMappings(value) {
		if validInputMapping(mapping) {
			continue
		}
		return &Error{
			File:    file,
			Field:   field,
			Message: fmt.Sprintf("unsupported input mapping {{%s}}", mapping),
		}
	}
	return nil
}

func inputMappings(value string) []string {
	var mappings []string
	for {
		start := strings.Index(value, "{{")
		if start < 0 {
			return mappings
		}
		value = value[start+2:]
		end := strings.Index(value, "}}")
		if end < 0 {
			return mappings
		}
		mappings = append(mappings, value[:end])
		value = value[end+2:]
	}
}

func validInputMapping(mapping string) bool {
	switch {
	case mapping == "subject":
		return true
	case strings.HasPrefix(mapping, "header."):
		return validMappingPath(mapping[len("header."):])
	case strings.HasPrefix(mapping, "body."):
		return validMappingPath(mapping[len("body."):])
	default:
		return false
	}
}

func validMappingPath(path string) bool {
	if path == "" {
		return false
	}
	for _, token := range strings.Split(path, ".") {
		if token == "" || strings.ContainsAny(token, " \t\r\n") {
			return false
		}
	}
	return true
}
