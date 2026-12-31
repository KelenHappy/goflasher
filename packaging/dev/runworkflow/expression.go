package main

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	expressionPattern = regexp.MustCompile(`\$\{\{(.*?)\}\}`)
	tokenPattern      = regexp.MustCompile(`^\s*(\|\||&&|==|!=|'(?:[^']|'')*'|[A-Za-z_][\w.-]*)\s*`)
)

// expand replaces every ${{ }} expression in text.
func (r runner) expand(text string) (string, error) {
	var firstErr error
	expanded := expressionPattern.ReplaceAllStringFunc(text, func(match string) string {
		value, err := r.evaluate(match[len("${{") : len(match)-len("}}")])
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return value
	})
	return expanded, firstErr
}

// evaluate supports what the workflows use: ||, &&, == and != over string
// literals and contexts. Anything else is an error rather than a guess.
func (r runner) evaluate(expression string) (string, error) {
	tokens, err := tokenize(expression)
	if err != nil {
		return "", err
	}
	var value string
	for _, alternative := range split(tokens, "||") {
		for _, operand := range split(alternative, "&&") {
			if value, err = r.compare(operand); err != nil {
				return "", fmt.Errorf("%w in expression %q", err, expression)
			}
			if !truthy(value) {
				break
			}
		}
		if truthy(value) {
			break
		}
	}
	return value, nil
}

// truthy treats the text "false" as false because comparisons yield text.
func truthy(value string) bool { return value != "" && value != "false" }

func tokenize(expression string) ([]string, error) {
	var tokens []string
	for rest := expression; strings.TrimSpace(rest) != ""; {
		match := tokenPattern.FindStringSubmatch(rest)
		if match == nil {
			return nil, fmt.Errorf("unsupported expression %q", expression)
		}
		tokens = append(tokens, match[1])
		rest = rest[len(match[0]):]
	}
	return tokens, nil
}

func split(tokens []string, operator string) [][]string {
	groups := [][]string{nil}
	for _, token := range tokens {
		if token == operator {
			groups = append(groups, nil)
			continue
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], token)
	}
	return groups
}

// compare evaluates a single operand or one == or != comparison.
func (r runner) compare(tokens []string) (string, error) {
	if len(tokens) == 1 {
		return r.lookup(tokens[0])
	}
	if len(tokens) != 3 || (tokens[1] != "==" && tokens[1] != "!=") {
		return "", fmt.Errorf("unsupported operand %q", strings.Join(tokens, " "))
	}
	left, err := r.lookup(tokens[0])
	if err != nil {
		return "", err
	}
	right, err := r.lookup(tokens[2])
	if err != nil {
		return "", err
	}
	return fmt.Sprint((left == right) == (tokens[1] == "==")), nil
}

// lookup resolves a literal or context. Repository variables and secrets are
// empty, which selects the unsigned build GitHub makes without them.
func (r runner) lookup(token string) (string, error) {
	if strings.HasPrefix(token, "'") {
		return strings.ReplaceAll(token[1:len(token)-1], "''", "'"), nil
	}
	if strings.HasPrefix(token, "vars.") || strings.HasPrefix(token, "secrets.") {
		return "", nil
	}
	if name, ok := strings.CutPrefix(token, "env."); ok {
		return r.env[name], nil
	}
	value, ok := r.contexts[token]
	if !ok {
		return "", fmt.Errorf("unsupported context %q", token)
	}
	return value, nil
}
