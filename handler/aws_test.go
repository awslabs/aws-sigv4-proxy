package handler

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDetermineServiceFromRegionalHost(t *testing.T) {
	for _, tc := range []struct {
		host   string
		name   string
		region string
	}{
		{"sts.eu-central-1.amazonaws.com", "sts", "eu-central-1"},
		{"sts.us-east-1.amazonaws.com", "sts", "us-east-1"},
		{"sts.amazonaws.com", "sts", "us-east-1"},
		{"s3.us-east-1.amazonaws.com", "s3", "us-east-1"},
		{"s3.amazonaws.com", "s3", "us-east-1"},
		{"s3.eu-west-1.amazonaws.com", "s3", "eu-west-1"},
	} {
		t.Run(tc.host, func(t *testing.T) {
			service := determineAWSServiceFromHost(tc.host)
			if service == nil {
				t.Fatal("endpoint not found")
			}
			assert.Equal(t, tc.name, service.SigningName)
			assert.Equal(t, tc.region, service.SigningRegion)
			assert.Equal(t, "https://"+tc.host, service.URL)
		})
	}
}
