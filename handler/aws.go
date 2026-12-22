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

package handler

import (
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go/aws/endpoints"
)

var services = map[string]endpoints.ResolvedEndpoint{}

func init() {
	// Triple nested loop - 😭
	for _, partition := range endpoints.DefaultPartitions() {

		for _, service := range partition.Services() {
			for _, endpoint := range service.Endpoints() {
				resolvedEndpoint, _ := endpoint.ResolveEndpoint()
				host := strings.Replace(resolvedEndpoint.URL, "https://", "", 1)
				services[host] = resolvedEndpoint
			}
		}
	}

	addRegionalEndpoints()

	// Add api gateway endpoints
	for region := range endpoints.AwsPartition().Regions() {
		host := fmt.Sprintf("execute-api.%s.amazonaws.com", region)
		services[host] = endpoints.ResolvedEndpoint{URL: fmt.Sprintf("https://%s", host), SigningMethod: "v4", SigningRegion: region, SigningName: "execute-api", PartitionID: "aws"}
	}
	// Add lambda function url endpoints
	for region := range endpoints.AwsPartition().Regions() {
		host := fmt.Sprintf("lambda-url.%s.on.aws", region)
		services[host] = endpoints.ResolvedEndpoint{URL: fmt.Sprintf("https://%s", host), SigningMethod: "v4", SigningRegion: region, SigningName: "lambda", PartitionID: "aws"}
	}
	// Add elasticsearch endpoints
	for region := range endpoints.AwsPartition().Regions() {
		host := fmt.Sprintf("%s.es.amazonaws.com", region)
		services[host] = endpoints.ResolvedEndpoint{URL: fmt.Sprintf("https://%s", host), SigningMethod: "v4", SigningRegion: region, SigningName: "es", PartitionID: "aws"}
	}
	// Add managed prometheus + workspace endpoints
	for region := range endpoints.AwsPartition().Regions() {
		hostAps := fmt.Sprintf("aps.%s.amazonaws.com", region)
		services[hostAps] = endpoints.ResolvedEndpoint{URL: fmt.Sprintf("https://%s", hostAps), SigningMethod: "v4", SigningRegion: region, SigningName: "aps", PartitionID: "aws"}

		hostApsws := fmt.Sprintf("aps-workspaces.%s.amazonaws.com", region)
		services[hostApsws] = endpoints.ResolvedEndpoint{URL: fmt.Sprintf("https://%s", hostApsws), SigningMethod: "v4", SigningRegion: region, SigningName: "aps", PartitionID: "aws"}
	}
}

// addRegionalEndpoints registers the regional hosts of services whose default
// endpoint resolves to a global host (sts.amazonaws.com, s3.amazonaws.com for
// us-east-1) or to a different signing region. The global hosts stay registered.
func addRegionalEndpoints() {
	regionalOptions := func(o *endpoints.Options) {
		o.STSRegionalEndpoint = endpoints.RegionalSTSEndpoint
		o.S3UsEast1RegionalEndpoint = endpoints.RegionalS3UsEast1Endpoint
	}
	for _, partition := range endpoints.DefaultPartitions() {
		for _, service := range partition.Services() {
			for _, endpoint := range service.Endpoints() {
				resolvedEndpoint, err := endpoint.ResolveEndpoint(regionalOptions)
				if err != nil {
					continue
				}
				services[strings.TrimPrefix(resolvedEndpoint.URL, "https://")] = resolvedEndpoint
			}
		}
	}
}

// determineAWSServiceFromHost returns the endpoint registered for host, or for its
// longest registered parent domain (e.g. mybucket.s3.us-west-2.amazonaws.com
// matches s3.us-west-2.amazonaws.com).
func determineAWSServiceFromHost(host string) *endpoints.ResolvedEndpoint {
	var service endpoints.ResolvedEndpoint
	var ok bool
	for host != "" {
		if service, ok = services[host]; ok {
			return &service
		}
		_, parent, found := strings.Cut(host, ".")
		if !found {
			break
		}
		host = parent
	}
	return nil
}
