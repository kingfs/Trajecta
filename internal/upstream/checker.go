package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	infraprobe "github.com/kingfs/Trajecta/internal/infra/probe"
	"github.com/kingfs/Trajecta/internal/platform/httpx"
)

// OpenAI Compatible Models Response Structure
type modelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	Models []struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	} `json:"models"`
}

func DiscoverModelsResolved(resolved ResolvedUpstream, client *http.Client) ([]string, error) {
	return DiscoverModelsResolvedContext(context.Background(), resolved, client)
}

// DiscoverModelsResolvedContext is DiscoverModelsResolved with a caller context
// so a cancelled request or expired deadline aborts the discovery call instead
// of leaving it to run until the client timeout.
func DiscoverModelsResolvedContext(ctx context.Context, resolved ResolvedUpstream, client *http.Client) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = defaultConnectivityHTTPClient()
	}
	targetURL, err := resolved.ConnectivityCheckURL()
	if err != nil {
		return nil, fmt.Errorf("build check url failed: %w", err)
	}
	req, err := http.NewRequest("GET", targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create check request failed: %w", err)
	}
	resolved.ApplyAuthHeaders(req.Header)
	req.Header.Set("Content-Type", "application/json")

	probed := infraprobe.Run(ctx, infraprobe.ProtocolChatCompletions, infraprobe.Target{
		URL:          targetURL,
		Method:       http.MethodGet,
		Headers:      req.Header,
		HTTPClient:   client,
		MaxBodyBytes: 8 << 20,
	})
	if probed.Err != nil {
		return nil, probed.Err
	}
	if probed.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream status: %d %s", probed.StatusCode, http.StatusText(probed.StatusCode))
	}
	return extractModelNames(probed.Raw)
}

func defaultConnectivityHTTPClient() *http.Client {
	return httpx.NewClient(httpx.ClientOptions{UserAgent: "trajecta-upstream-check"}).HTTP()
}

func extractModelNames(body []byte) ([]string, error) {
	var payload modelsResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}

	models := make([]string, 0, len(payload.Data)+len(payload.Models))
	for _, item := range payload.Data {
		if item.ID != "" {
			models = append(models, item.ID)
		}
	}
	for _, item := range payload.Models {
		switch {
		case item.Name != "":
			models = append(models, item.Name)
		case item.ID != "":
			models = append(models, item.ID)
		}
	}
	return models, nil
}
