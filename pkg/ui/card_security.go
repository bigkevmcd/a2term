package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
)

// formatSecurity describes the security schemes a card declares and the requirements on them. It
// returns an empty string for a card which declares neither.
func formatSecurity(card *a2a.AgentCard) string {
	if len(card.SecuritySchemes) == 0 && len(card.SecurityRequirements) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Security\n")
	if len(card.SecuritySchemes) > 0 {
		sb.WriteString("  Schemes\n")
		for _, name := range sortedKeys(card.SecuritySchemes) {
			summary, details := describeScheme(card.SecuritySchemes[name])
			fmt.Fprintf(&sb, "    %s: %s\n", name, summary)
			for _, line := range details {
				fmt.Fprintf(&sb, "      %s\n", line)
			}
		}
	}
	if len(card.SecurityRequirements) > 0 {
		sb.WriteString("  Requires one of\n")
		for _, requirement := range card.SecurityRequirements {
			fmt.Fprintf(&sb, "    %s\n", formatRequirement(requirement))
		}
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

// formatRequirements joins the alternatives of a requirement list on one line.
func formatRequirements(options a2a.SecurityRequirementsOptions) string {
	alternatives := make([]string, 0, len(options))
	for _, requirement := range options {
		alternatives = append(alternatives, formatRequirement(requirement))
	}
	return strings.Join(alternatives, "; ")
}

// formatRequirement lists the schemes which must all be satisfied, with their scopes.
func formatRequirement(requirement a2a.SecurityRequirements) string {
	schemes := make([]string, 0, len(requirement))
	for _, name := range sortedKeys(requirement) {
		entry := string(name)
		if scopes := requirement[name]; len(scopes) > 0 {
			entry += " [" + strings.Join(scopes, ", ") + "]"
		}
		schemes = append(schemes, entry)
	}
	return strings.Join(schemes, " + ")
}

// describeScheme returns a one line summary of a scheme and any lines of detail.
func describeScheme(scheme a2a.SecurityScheme) (string, []string) {
	switch s := scheme.(type) {
	case a2a.APIKeySecurityScheme:
		return fmt.Sprintf("API key in %s %s", s.Location, s.Name), nil
	case a2a.HTTPAuthSecurityScheme:
		if s.BearerFormat != "" {
			return fmt.Sprintf("HTTP %s (%s)", s.Scheme, s.BearerFormat), nil
		}
		return "HTTP " + s.Scheme, nil
	case a2a.MutualTLSSecurityScheme:
		return "Mutual TLS", nil
	case a2a.OpenIDConnectSecurityScheme:
		return fmt.Sprintf("OpenID Connect (%s)", s.OpenIDConnectURL), nil
	case a2a.OAuth2SecurityScheme:
		summary, details := describeFlow(s.Flows)
		if s.Oauth2MetadataURL != "" {
			// Metadata comes before the scopes, which end the list.
			at := len(details)
			if at > 0 && strings.HasPrefix(details[at-1], "Scopes: ") {
				at--
			}
			details = slices.Insert(details, at, "Metadata URL: "+s.Oauth2MetadataURL)
		}
		return summary, details
	default:
		return fmt.Sprintf("%T", scheme), nil
	}
}

// describeFlow summarises an OAuth 2.0 flow and lists its URLs and scopes.
func describeFlow(flows a2a.OAuthFlows) (string, []string) {
	var (
		summary                      string
		authURL, deviceURL, tokenURL string
		pkce                         bool
		scopes                       map[string]string
	)
	switch f := flows.(type) {
	case a2a.AuthorizationCodeOAuthFlow:
		summary, authURL, tokenURL, scopes, pkce = "authorization code", f.AuthorizationURL, f.TokenURL, f.Scopes, f.PKCERequired
	case a2a.ClientCredentialsOAuthFlow:
		summary, tokenURL, scopes = "client credentials", f.TokenURL, f.Scopes
	case a2a.ImplicitOAuthFlow:
		summary, authURL, scopes = "implicit", f.AuthorizationURL, f.Scopes
	case a2a.PasswordOAuthFlow:
		summary, tokenURL, scopes = "password", f.TokenURL, f.Scopes
	case a2a.DeviceCodeOAuthFlow:
		summary, deviceURL, tokenURL, scopes = "device code", f.DeviceAuthorizationURL, f.TokenURL, f.Scopes
	default:
		return "OAuth 2.0", nil
	}
	summary = "OAuth 2.0 " + summary
	if pkce {
		summary += " (PKCE required)"
	}

	var details []string
	for _, url := range []struct{ label, value string }{
		{"Authorization URL", authURL}, {"Device authorization URL", deviceURL}, {"Token URL", tokenURL},
	} {
		if url.value != "" {
			details = append(details, fmt.Sprintf("%s: %s", url.label, url.value))
		}
	}
	if len(scopes) > 0 {
		entries := make([]string, 0, len(scopes))
		for _, name := range sortedKeys(scopes) {
			if description := scopes[name]; description != "" {
				name += " (" + description + ")"
			}
			entries = append(entries, name)
		}
		details = append(details, "Scopes: "+strings.Join(entries, ", "))
	}
	return summary, details
}

// sortedKeys returns the keys of m in order, so output is stable.
func sortedKeys[K ~string, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
