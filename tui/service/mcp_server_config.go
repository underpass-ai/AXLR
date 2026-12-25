package service

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/plugins"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// MCPServerConfig is one MCP server the service registers besides its
// engines. It speaks Streamable HTTP: a command the service would launch
// stays out, since it would run with the service's own account.
type MCPServerConfig struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// BearerTokenFile holds the token sent with every request, read again
	// for each one, so a rotated secret needs no restart.
	BearerTokenFile string `json:"bearer_token_file,omitempty"`
	// Approval is the mode of all its tools; manual when absent.
	Approval domain.ApprovalMode `json:"approval,omitempty"`
}

const (
	maxMCPServers      = 16
	maxBearerTokenSize = 16 << 10
)

func validateMCPServers(servers []MCPServerConfig, engines []string) error {
	if len(servers) > maxMCPServers {
		return fmt.Errorf("mcp_servers: at most %d servers", maxMCPServers)
	}
	taken := map[string]bool{}
	for _, engine := range engines {
		taken[engine] = true
	}
	for _, server := range servers {
		if _, err := root.NewPluginID(server.Name); err != nil {
			return fmt.Errorf("mcp_servers: %q is not a server name", server.Name)
		}
		if taken[server.Name] {
			return fmt.Errorf("mcp_servers: the name %s is taken", server.Name)
		}
		taken[server.Name] = true
		if server.Approval != "" && server.Approval.Validate() != nil {
			return fmt.Errorf("mcp_servers: the approval of %s must be manual or auto", server.Name)
		}
		if _, err := server.registration(); err != nil {
			// Not the URL: its query may carry a credential.
			return fmt.Errorf("mcp_servers: %s needs an http or https url without user or fragment", server.Name)
		}
		if server.BearerTokenFile == "" {
			continue
		}
		if !filepath.IsAbs(server.BearerTokenFile) || strings.ContainsRune(server.BearerTokenFile, 0) {
			return fmt.Errorf("mcp_servers: the bearer_token_file of %s must be an absolute path", server.Name)
		}
		if !server.confidential() {
			return fmt.Errorf("mcp_servers: %s would send its token in clear; use https", server.Name)
		}
	}
	return nil
}

// confidential reports an endpoint a token may travel to: https, or this
// host itself.
func (c MCPServerConfig) confidential() bool {
	endpoint, err := url.Parse(c.URL)
	if err != nil {
		return false
	}
	ip := net.ParseIP(endpoint.Hostname())
	return endpoint.Scheme == "https" || endpoint.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

func (c MCPServerConfig) registration() (plugins.Registration, error) {
	registration, err := plugins.NewRegistration(plugins.Manifest{ID: root.PluginID(c.Name), URL: c.URL, AllowAll: true}, nil)
	if err != nil {
		return plugins.Registration{}, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 5 * time.Minute
	registration.HTTPClient = &http.Client{
		Transport: bearerTransport{file: c.BearerTokenFile, next: transport},
		// A redirect would take the token, and the calls, to an address
		// nobody configured.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("the MCP server redirects; configure its final url")
		},
	}
	return registration, nil
}

func (c MCPServerConfig) profile() domain.PluginProfile {
	approval := c.Approval
	if approval == "" {
		approval = domain.ApprovalManual
	}
	return domain.PluginProfile{ID: root.PluginID(c.Name), Name: root.Text(c.Name), Purpose: domain.PluginPurposeTools, Approval: approval}
}

// bearerTransport adds the file's token to each request.
type bearerTransport struct {
	file string
	next http.RoundTripper
}

func (t bearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if t.file == "" {
		return t.next.RoundTrip(request)
	}
	info, err := os.Stat(t.file)
	if err != nil {
		return nil, errors.New("the MCP server's bearer token is unavailable")
	}
	if info.Size() > maxBearerTokenSize {
		return nil, errors.New("the MCP server's bearer token file is too large")
	}
	data, err := os.ReadFile(t.file)
	token := strings.TrimSpace(string(data))
	if err != nil || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("the MCP server's bearer token is unavailable")
	}
	sent := request.Clone(request.Context())
	sent.Header.Set("Authorization", "Bearer "+token)
	return t.next.RoundTrip(sent)
}
