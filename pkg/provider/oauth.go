package provider

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	oauthAuthorizeURL  = "https://slack.com/oauth/v2/authorize"
	oauthAccessURL     = "https://slack.com/api/oauth.v2.access"
	oauthCallbackPath  = "/slack/oauth/callback"
	defaultOAuthHost   = "localhost"
	defaultOAuthBind   = "127.0.0.1"
	defaultOAuthPort   = 8765
	oauthShutdownDelay = 5 * time.Second
)

var oauthUserScopes = []string{
	"channels:history",
	"channels:read",
	"groups:history",
	"groups:read",
	"im:history",
	"im:read",
	"im:write",
	"mpim:history",
	"mpim:read",
	"mpim:write",
	"users:read",
	"chat:write",
	"search:read",
}

type oauthResult struct {
	code string
	err  error
}

type slackOAuthAccessResponse struct {
	OK          bool   `json:"ok"`
	Error       string `json:"error"`
	AccessToken string `json:"access_token"`
	AuthedUser  struct {
		ID          string `json:"id"`
		Scope       string `json:"scope"`
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	} `json:"authed_user"`
}

func performOAuthCodeFlow(ctx context.Context, clientID, clientSecret string, logger *zap.Logger) (string, error) {
	host := os.Getenv("SLACK_MCP_OAUTH_HOST")
	if host == "" {
		host = defaultOAuthHost
	}
	port := os.Getenv("SLACK_MCP_OAUTH_PORT")
	if port == "" {
		port = strconv.Itoa(defaultOAuthPort)
	}
	bindHost := os.Getenv("SLACK_MCP_OAUTH_BIND")
	if bindHost == "" {
		if host == defaultOAuthHost {
			bindHost = defaultOAuthBind
		} else {
			bindHost = host
		}
	}

	redirectURI := fmt.Sprintf("http://%s%s", net.JoinHostPort(host, port), oauthCallbackPath)

	state, err := generateOAuthState(32)
	if err != nil {
		return "", fmt.Errorf("generate oauth state: %w", err)
	}

	resultCh := make(chan oauthResult, 1)
	mux := http.NewServeMux()
	var once sync.Once

	mux.HandleFunc(oauthCallbackPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		query := r.URL.Query()

		if query.Get("state") != state {
			http.Error(w, "invalid state parameter", http.StatusBadRequest)
			once.Do(func() {
				resultCh <- oauthResult{err: fmt.Errorf("slack oauth: invalid state parameter")}
			})
			return
		}

		if errCode := query.Get("error"); errCode != "" {
			description := query.Get("error_description")
			reason := errCode
			if description != "" {
				reason = fmt.Sprintf("%s: %s", errCode, description)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, oauthErrorPage(reason))
			once.Do(func() {
				resultCh <- oauthResult{err: fmt.Errorf("slack oauth: %s", reason)}
			})
			return
		}

		code := query.Get("code")
		if code == "" {
			http.Error(w, "missing code parameter", http.StatusBadRequest)
			once.Do(func() {
				resultCh <- oauthResult{err: fmt.Errorf("slack oauth: missing authorization code")}
			})
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, oauthSuccessHTML)
		once.Do(func() {
			resultCh <- oauthResult{code: code}
		})
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, oauthLandingHTML)
	})

	server := &http.Server{Handler: mux}

	listener, err := net.Listen("tcp", net.JoinHostPort(bindHost, port))
	if err != nil {
		return "", fmt.Errorf("start oauth callback server on %s:%s: %w", host, port, err)
	}

	errCh := make(chan error, 1)
	go func() {
		if serveErr := server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
	}()

	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), oauthShutdownDelay)
		defer cancel()
		if shutdownErr := server.Shutdown(shutdownCtx); shutdownErr != nil && !errors.Is(shutdownErr, context.Canceled) && !errors.Is(shutdownErr, http.ErrServerClosed) {
			logger.Warn("failed to shut down OAuth callback server", zap.Error(shutdownErr))
		}
	}()

	authURL := buildAuthorizationURL(clientID, redirectURI, state)

	logger.Info("Starting Slack OAuth authorization flow",
		zap.String("authorize_url", authURL),
		zap.String("redirect_uri", redirectURI),
		zap.Strings("user_scopes", oauthUserScopes),
	)
	logger.Info("Waiting for Slack OAuth callback",
		zap.String("listen_address", listener.Addr().String()),
		zap.String("redirect_uri", redirectURI),
	)

	select {
	case res := <-resultCh:
		if res.err != nil {
			return "", res.err
		}
		token, tokenErr := exchangeAuthorizationCode(ctx, clientID, clientSecret, res.code, redirectURI)
		if tokenErr != nil {
			return "", tokenErr
		}
		logger.Info("Slack OAuth authorization completed successfully")
		return token, nil
	case serveErr := <-errCh:
		return "", fmt.Errorf("oauth callback server error: %w", serveErr)
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func buildAuthorizationURL(clientID, redirectURI, state string) string {
	values := url.Values{}
	values.Set("client_id", clientID)
	values.Set("redirect_uri", redirectURI)
	values.Set("state", state)
	values.Set("user_scope", strings.Join(oauthUserScopes, ","))
	return oauthAuthorizeURL + "?" + values.Encode()
}

func exchangeAuthorizationCode(ctx context.Context, clientID, clientSecret, code, redirectURI string) (string, error) {
	values := url.Values{}
	values.Set("client_id", clientID)
	values.Set("client_secret", clientSecret)
	values.Set("code", code)
	values.Set("redirect_uri", redirectURI)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthAccessURL, strings.NewReader(values.Encode()))
	if err != nil {
		return "", fmt.Errorf("create oauth access request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("send oauth access request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read oauth access response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("slack oauth: unexpected status %d: %s", resp.StatusCode, string(body))
	}

	var parsed slackOAuthAccessResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("decode oauth access response: %w", err)
	}

	if !parsed.OK {
		if parsed.Error == "" {
			parsed.Error = "unknown_error"
		}
		return "", fmt.Errorf("slack oauth: access rejected: %s", parsed.Error)
	}

	token := parsed.AuthedUser.AccessToken
	if token == "" {
		token = parsed.AccessToken
	}
	if token == "" {
		return "", errors.New("slack oauth: response did not include an access token")
	}

	return token, nil
}

func generateOAuthState(size int) (string, error) {
	if size <= 0 {
		size = 32
	}
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func oauthErrorPage(reason string) string {
	return fmt.Sprintf(oauthErrorHTMLTemplate, html.EscapeString(reason))
}

const oauthSuccessHTML = `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="utf-8" />
    <title>Slack MCP OAuth</title>
    <style>
        body { font-family: sans-serif; text-align: center; margin-top: 10vh; }
        h1 { color: #1264A3; }
    </style>
</head>
<body>
    <h1>Authorization Complete</h1>
    <p>You can return to Slack MCP Server. This window can be closed.</p>
</body>
</html>`

const oauthErrorHTMLTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="utf-8" />
    <title>Slack MCP OAuth</title>
    <style>
        body { font-family: sans-serif; text-align: center; margin-top: 10vh; }
        h1 { color: #E01E5A; }
    </style>
</head>
<body>
    <h1>Authorization Failed</h1>
    <p>%s</p>
    <p>You can close this window and retry from the terminal.</p>
</body>
</html>`

const oauthLandingHTML = `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="utf-8" />
    <title>Slack MCP OAuth</title>
    <style>
        body { font-family: sans-serif; text-align: center; margin-top: 10vh; }
        h1 { color: #1264A3; }
    </style>
</head>
<body>
    <h1>Slack MCP OAuth Callback</h1>
    <p>The Slack MCP Server is waiting for authorization to complete. Return to your terminal to continue.</p>
</body>
</html>`
