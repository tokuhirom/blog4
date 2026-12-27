package internal

import (
	"reflect"
	"testing"
)

func TestConfig_GetHubUrls(t *testing.T) {
	tests := []struct {
		name     string
		hubUrls  string
		localDev bool
		want     []string
	}{
		{
			name:    "default hub URLs when HubUrls is empty",
			hubUrls: "",
			want: []string{
				"https://pubsubhubbub.appspot.com/",
				"https://pubsubhubbub.superfeedr.com/",
			},
		},
		{
			name:    "custom hub URLs",
			hubUrls: "https://hub1.example.com,https://hub2.example.com",
			want: []string{
				"https://hub1.example.com",
				"https://hub2.example.com",
			},
		},
		{
			name:    "single custom hub URL",
			hubUrls: "https://hub.example.com",
			want: []string{
				"https://hub.example.com",
			},
		},
		{
			name:     "no hubs in local development by default",
			localDev: true,
			want:     nil,
		},
		{
			name:     "explicit hub URLs in local development",
			hubUrls:  "https://hub.example.com",
			localDev: true,
			want:     []string{"https://hub.example.com"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Config{
				HubUrls:  tt.hubUrls,
				LocalDev: tt.localDev,
			}
			if got := c.GetHubUrls(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Config.GetHubUrls() = %v, want %v", got, tt.want)
			}
		})
	}
}
