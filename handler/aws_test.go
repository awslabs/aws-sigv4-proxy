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

func TestDetermineServiceFromHostSubdomain(t *testing.T) {
	for _, tc := range []struct {
		host   string
		name   string
		region string
	}{
		{"mybucket.s3.us-west-2.amazonaws.com", "s3", "us-west-2"},
		{"a.b.s3.us-west-2.amazonaws.com", "s3", "us-west-2"},
		{"x.portal.sso.eu-north-1.amazonaws.com", "portal.sso", "eu-north-1"},
		{"x.sso.eu-north-1.amazonaws.com", "sso", "eu-north-1"},
		{"x.api.tunneling.iot.us-west-1.amazonaws.com", "api.tunneling.iot", "us-west-1"},
	} {
		t.Run(tc.host, func(t *testing.T) {
			// Repeat because the lookup must not depend on map iteration order.
			for i := 0; i < 50; i++ {
				service := determineAWSServiceFromHost(tc.host)
				if service == nil {
					t.Fatal("endpoint not found")
				}
				assert.Equal(t, tc.name, service.SigningName)
				assert.Equal(t, tc.region, service.SigningRegion)
			}
		})
	}
}

func TestDetermineServiceFromUnknownHost(t *testing.T) {
	for _, host := range []string{
		"unknown.example.com",
		"sts.amazonaws.com.example.com",
		"xsts.amazonaws.com",
		"amazonaws.com",
		"",
	} {
		t.Run(host, func(t *testing.T) {
			assert.Nil(t, determineAWSServiceFromHost(host))
		})
	}
}

func BenchmarkDetermineAWSServiceFromHost(b *testing.B) {
	for _, host := range []string{
		"sts.eu-central-1.amazonaws.com",
		"mybucket.s3.us-west-2.amazonaws.com",
		"unknown.example.com",
	} {
		b.Run(host, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				determineAWSServiceFromHost(host)
			}
		})
	}
}
