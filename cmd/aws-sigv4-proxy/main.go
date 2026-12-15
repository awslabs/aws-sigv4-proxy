/*
 * Copyright 2020 Amazon.com, Inc. or its affiliates. All Rights Reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License").
 * You may not use this file except in compliance with the License.
 * A copy of the License is located at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * or in the "license" file accompanying this file. This file is distributed
 * on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either
 * express or implied. See the License for the specific language governing
 * permissions and limitations under the License.
 */

package main

import (
	"crypto/tls"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/awslabs/aws-sigv4-proxy/handler"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/credentials/stscreds"
	"github.com/aws/aws-sdk-go/aws/endpoints"
	"github.com/aws/aws-sdk-go/aws/session"
	v4 "github.com/aws/aws-sdk-go/aws/signer/v4"
	"github.com/aws/smithy-go/aws-http-auth/sigv4a"
	httpauthv4 "github.com/aws/smithy-go/aws-http-auth/v4"
	log "github.com/sirupsen/logrus"
	"gopkg.in/alecthomas/kingpin.v2"
)

var (
	debug                  = kingpin.Flag("verbose", "Enable additional logging, implies all the log-* options").Short('v').Bool()
	logFailedResponse      = kingpin.Flag("log-failed-requests", "Log 4xx and 5xx response body").Bool()
	logSinging             = kingpin.Flag("log-signing-process", "Log sigv4 signing process").Bool()
	port                   = kingpin.Flag("port", "TCP network address (port and optional ip/hostname) for HTTP server to listen on. E.g., :8080, 127.0.0.1:8080, or example.com:80").Default(":8080").String()
	strip                  = kingpin.Flag("strip", "Headers to strip from incoming request").Short('s').Strings()
	customHeaders          = kingpin.Flag("custom-headers", "Comma-separated list of custom headers in key=value format").String()
	duplicateHeaders       = kingpin.Flag("duplicate-headers", "Duplicate headers to an X-Original- prefix name").Strings()
	roleArn                = kingpin.Flag("role-arn", "Amazon Resource Name (ARN) of the role to assume").String()
	signingNameOverride    = kingpin.Flag("name", "AWS Service to sign for").String()
	signingHostOverride    = kingpin.Flag("sign-host", "Host to sign for").String()
	hostOverride           = kingpin.Flag("host", "Host to proxy to").String()
	regionOverride         = kingpin.Flag("region", "AWS region to sign for").String()
	disableSSLVerification = kingpin.Flag("no-verify-ssl", "Disable peer SSL certificate validation").Bool()
	idleConnTimeout        = kingpin.Flag("transport.idle-conn-timeout", "Idle timeout to the upstream service").Default("40s").Duration()
	maxIdleConnsPerHost    = kingpin.Flag("transport.max-idle-conns-per-host", "Maximum idle (keep-alive) connections to keep per upstream host").Default("2").Int()
	schemeOverride         = kingpin.Flag("upstream-url-scheme", "Protocol to proxy with").String()
	unsignedPayload        = kingpin.Flag("unsigned-payload", "Prevent signing of the payload").Default("false").Bool()
	signingAlgorithm       = kingpin.Flag("signing-algorithm", "Signing algorithm: sigv4 (one Region, the default) or sigv4a (every Region in --region-set). sigv4a needs --name").Default("sigv4").Enum("sigv4", "sigv4a")
	regionSet              = kingpin.Flag("region-set", "Comma-separated Regions a SigV4A signature is valid for, e.g. us-east-1,ca-central-1, or * for all").Default("*").String()
)

type awsLoggerAdapter struct {
}

// Log implements aws.Logger.Log
func (awsLoggerAdapter) Log(args ...interface{}) {
	log.Info(args...)
}

func main() {
	kingpin.Parse()

	log.SetLevel(log.InfoLevel)
	if *debug {
		log.SetLevel(log.DebugLevel)
	}

	// Initialize an http.Header object for custom headers
	customHeadersParsed := make(http.Header)

	// Parse and add custom headers if provided
	if *customHeaders != "" {
		// Split the headers into key-value pairs
		headers := strings.Split(*customHeaders, ",")

		for _, h := range headers {
			// Split each header into key and value
			kv := strings.SplitN(h, "=", 2)
			if len(kv) != 2 {
				log.Warnf("Invalid header format: [%s], skipping", h)
				continue
			}

			// Add the header to the custom headers
			customHeadersParsed.Add(kv[0], kv[1])
		}
	}

	sessionOptions := session.Options{
		SharedConfigState: session.SharedConfigEnable,
	}

	sessionConfig := aws.Config{}
	if v := os.Getenv("AWS_STS_REGIONAL_ENDPOINTS"); len(v) == 0 {
		sessionConfig.STSRegionalEndpoint = endpoints.RegionalSTSEndpoint
	}

	sessionConfig.CredentialsChainVerboseErrors = aws.Bool(shouldLogSigning())

	sessionOptions.Config.MergeIn(&sessionConfig)
	session, err := session.NewSessionWithOptions(sessionOptions)
	if err != nil {
		log.Fatal(err)
	}

	if *regionOverride != "" {
		session.Config.Region = regionOverride
	}

	// For STS regional endpoint to be effective config's region must be set.
	if *session.Config.Region == "" {
		defaultRegion := "us-east-1"
		session.Config.Region = &defaultRegion
	}

	if *disableSSLVerification {
		log.Warn("Peer SSL Certificate validation is DISABLED")
		http.DefaultTransport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	http.DefaultTransport.(*http.Transport).IdleConnTimeout = *idleConnTimeout
	http.DefaultTransport.(*http.Transport).MaxIdleConnsPerHost = *maxIdleConnsPerHost

	var credentials *credentials.Credentials
	if *roleArn != "" {
		credentials = stscreds.NewCredentials(session, *roleArn, func(p *stscreds.AssumeRoleProvider) {
			p.RoleSessionName = roleSessionName()
		})
	} else {
		credentials = session.Config.Credentials
	}

	signer := v4.NewSigner(credentials, func(s *v4.Signer) {
		if shouldLogSigning() {
			s.Logger = awsLoggerAdapter{}
			s.Debug = aws.LogDebugWithSigning
		}
		s.UnsignedPayload = *unsignedPayload
	})
	var signerV4A *sigv4a.Signer
	var regions []string
	if *signingAlgorithm == "sigv4a" {
		if *signingNameOverride == "" {
			log.Fatal("--signing-algorithm sigv4a needs --name (the service to sign for)")
		}
		for _, r := range strings.Split(*regionSet, ",") {
			if r = strings.TrimSpace(r); r != "" {
				regions = append(regions, r)
			}
		}
		if len(regions) == 0 {
			log.Fatal("--region-set is empty")
		}
		signerV4A = sigv4a.New(func(o *httpauthv4.SignerOptions) {
			// Send x-amz-content-sha256 (UNSIGNED-PAYLOAD with --unsigned-payload), as VPC
			// Lattice requires.
			o.AddPayloadHashHeader = true
		})
		log.WithFields(log.Fields{"region_set": regions}).Infof("Signing with SigV4A for %s", strings.Join(regions, ","))
	}

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	log.WithFields(log.Fields{"CcustomHeadersParsed": reflect.ValueOf(customHeadersParsed).MapKeys()}).Infof("Custom headers, values are redacted: %s", reflect.ValueOf(customHeadersParsed).MapKeys())
	log.WithFields(log.Fields{"StripHeaders": *strip}).Infof("Stripping headers %s", *strip)
	log.WithFields(log.Fields{"DuplicateHeaders": *duplicateHeaders}).Infof("Duplicating headers %s", *duplicateHeaders)
	log.WithFields(log.Fields{"port": *port}).Infof("Listening on %s", *port)

	log.Fatal(
		http.ListenAndServe(*port, &handler.Handler{
			ProxyClient: &handler.ProxyClient{
				Signer:                  signer,
				Client:                  client,
				StripRequestHeaders:     *strip,
				CustomHeaders:           customHeadersParsed,
				DuplicateRequestHeaders: *duplicateHeaders,
				SigningNameOverride:     *signingNameOverride,
				SigningHostOverride:     *signingHostOverride,
				HostOverride:            *hostOverride,
				RegionOverride:          *regionOverride,
				LogFailedRequest:        *logFailedResponse,
				SchemeOverride:          *schemeOverride,
				SigV4A:                  signerV4A,
				Credentials:             credentials,
				RegionSet:               regions,
				UnsignedPayload:         *unsignedPayload,
			},
		}),
	)
}

func shouldLogSigning() bool {
	return *logSinging || *debug
}

func roleSessionName() string {
	return roleSessionNameWithHostname(os.Hostname)
}

func roleSessionNameWithHostname(hostnameFn func() (string, error)) string {
	if env := os.Getenv("AWS_ROLE_SESSION_NAME"); env != "" {
		return env
	}

	sessionName := "aws-sigv4-proxy-"
	if hostname, err := hostnameFn(); err == nil {
		sessionName += hostname
	} else {
		sessionName += strconv.FormatInt(time.Now().Unix(), 10)
	}

	if len(sessionName) > 64 {
		return sessionName[:64]
	}
	return sessionName
}
