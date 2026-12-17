package likemodel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
)

var (
	LikeModelServer      = utils.GetEnv("LIKE_MODEL_SERVER", "http://like-model-server:8000")
	ProbabilityThreshold = utils.GetEnvFloat("PROBABILITY_THRESHOLD", "0.95")
)

func init() {
	fmt.Printf("Using %s...\n", LikeModelServer)
	for {
		resp, err := http.Get(LikeModelServer)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		fmt.Printf("%v, waiting for %s to come up...\n", err, LikeModelServer)
		time.Sleep(5 * time.Second)
	}
}

var client = &http.Client{Transport: tracing.Transport(nil, "like-model")}

func Classify(ctx context.Context, text string) (bool, error) {
	jsonData := map[string]interface{}{
		"text": text,
	}
	jsonBytes, _ := json.Marshal(jsonData)

	req, err := http.NewRequestWithContext(ctx, "POST", LikeModelServer+"/classify", bytes.NewBuffer(jsonBytes))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")

	var response *http.Response
	response, err = client.Do(req)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()

	var result ClassificationResult
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return false, err
	}

	if !result.Certain {
		return false, nil
	}

	if result.Probability < ProbabilityThreshold {
		return false, nil
	}

	return true, nil
}
