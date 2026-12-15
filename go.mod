module github.com/awslabs/aws-sigv4-proxy

go 1.26.9

require (
	github.com/aws/aws-sdk-go v1.55.8
	github.com/aws/smithy-go/aws-http-auth v1.2.2
	github.com/sirupsen/logrus v1.9.4
	github.com/stretchr/testify v1.11.1
	gopkg.in/alecthomas/kingpin.v2 v2.2.6
)

require (
	github.com/alecthomas/template v0.0.0-20190718012654-fb15b899a751 // indirect
	github.com/alecthomas/units v0.0.0-20231202071711-9a357b53e9c9 // indirect
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/jmespath/go-jmespath v0.4.0 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	golang.org/x/sys v0.21.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace golang.org/x/net => golang.org/x/net v0.7.0
