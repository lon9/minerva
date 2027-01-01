package paging_test

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// Golden fixtures shared with the other SDK languages (sdk/testdata/paging.json).
func TestGolden_Paging(t *testing.T) {
	var fixture struct {
		Cases []struct {
			Name  string `json:"name"`
			Pages map[string]struct {
				Items []string `json:"items"`
				Next  string   `json:"next"`
				Error string   `json:"error"`
			} `json:"pages"`
			TakeLimit int `json:"takeLimit"`
			Expect    struct {
				Items   []string `json:"items"`
				Fetched []string `json:"fetched"`
				Error   bool     `json:"error"`
			} `json:"expect"`
		} `json:"cases"`
	}
	data, err := os.ReadFile("../../../testdata/paging.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			// Arrange
			fetched := []string{}
			fetch := func(token string) ([]string, string, error) {
				fetched = append(fetched, token)
				p := tc.Pages[token]
				if p.Error != "" {
					return nil, "", errors.New(p.Error)
				}
				return p.Items, p.Next, nil
			}

			// Act
			items, sawErr := []string{}, false
			for item, err := range paging.All(fetch) {
				if err != nil {
					sawErr = true
					break
				}
				items = append(items, item)
				if tc.TakeLimit > 0 && len(items) == tc.TakeLimit {
					break
				}
			}

			// Assert
			if !slices.Equal(items, tc.Expect.Items) || !slices.Equal(fetched, tc.Expect.Fetched) || sawErr != tc.Expect.Error {
				t.Errorf("items=%v fetched=%v err=%v; want %v %v %v", items, fetched, sawErr, tc.Expect.Items, tc.Expect.Fetched, tc.Expect.Error)
			}
		})
	}
}
