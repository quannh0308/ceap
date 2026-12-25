module github.com/quannh0308/ceap/services

go 1.26.0

require (
	github.com/aws/aws-lambda-go v1.55.1
	github.com/aws/aws-sdk-go-v2 v1.49.1
	github.com/aws/aws-sdk-go-v2/config v1.33.29
	github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue v1.21.28
	github.com/aws/aws-sdk-go-v2/service/athena v1.70.0
	github.com/aws/aws-sdk-go-v2/service/bedrockruntime v1.65.0
	github.com/aws/aws-sdk-go-v2/service/cloudformation v1.88.0
	github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider v1.81.0
	github.com/aws/aws-sdk-go-v2/service/dynamodb v1.75.0
	github.com/aws/aws-sdk-go-v2/service/eventbridge v1.56.0
	github.com/aws/aws-sdk-go-v2/service/firehose v1.53.0
	github.com/aws/aws-sdk-go-v2/service/s3 v1.118.0
	github.com/aws/aws-sdk-go-v2/service/secretsmanager v1.52.0
	github.com/aws/aws-sdk-go-v2/service/sesv2 v1.81.0
	github.com/aws/aws-sdk-go-v2/service/sfn v1.54.0
	github.com/aws/aws-sdk-go-v2/service/sns v1.49.0
	github.com/aws/smithy-go v1.29.0
	github.com/awslabs/aws-lambda-go-api-proxy v0.16.2
	github.com/google/go-cmp v0.7.0
	github.com/oapi-codegen/runtime v1.10.0
	github.com/oklog/ulid/v2 v2.1.2
	go.yaml.in/yaml/v4 v4.0.0
	golang.org/x/term v0.49.0
	pgregory.net/rapid v1.3.0
)

require github.com/aws/aws-sdk-go-v2/service/glue v1.179.0

require github.com/aws/aws-sdk-go-v2/service/scheduler v1.28.0

require (
	github.com/aws/aws-sdk-go-v2/service/cloudwatch v1.78.1
	github.com/aws/aws-sdk-go-v2/service/iam v1.53.0
	github.com/aws/aws-sdk-go-v2/service/lambda v1.120.0
	github.com/aws/aws-sdk-go-v2/service/s3vectors v1.20.0
	github.com/aws/aws-sdk-go-v2/service/servicequotas v1.33.0
	github.com/aws/aws-sdk-go-v2/service/sqs v1.54.1
)

require github.com/aws/aws-sdk-go-v2/service/sagemakerruntime v1.51.0 // indirect

require (
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/modelcontextprotocol/go-sdk v1.9.1
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/oauth2 v0.35.0 // indirect
	golang.org/x/time v0.15.0 // indirect
)

require (
	github.com/apapsch/go-jsonmerge/v2 v2.0.0 // indirect
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.7.30 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.21.10
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.13 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.16 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.16 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.16 // indirect
	github.com/aws/aws-sdk-go-v2/service/dynamodbstreams v1.49.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.28 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.11.17 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/endpoint-discovery v1.13.16 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.16 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.20.16 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.15.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.40.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.45.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.56.0
	github.com/getkin/kin-openapi v0.153.0 // indirect
	github.com/go-openapi/jsonpointer v1.0.2 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/oapi-codegen/oapi-codegen/v2 v2.9.0 // indirect
	github.com/oasdiff/yaml v0.1.3 // indirect
	github.com/oasdiff/yaml3 v0.0.16 // indirect
	github.com/quannh0308/ceap/apps v0.0.0
	github.com/quannh0308/ceap/packs v0.0.0
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	github.com/theory/jsonpath v0.12.3 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/sync v0.25.0
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.44.0
	golang.org/x/tools v0.53.0 // indirect
)

tool github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen

replace github.com/quannh0308/ceap/apps => ../apps

replace github.com/quannh0308/ceap/packs => ../packs
