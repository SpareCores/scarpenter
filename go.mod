module github.com/SpareCores/scarpenter

go 1.26.10

require (
	cloud.google.com/go/compute v1.77.0
	github.com/Azure/azure-sdk-for-go/sdk/azcore v1.24.1
	github.com/Azure/azure-sdk-for-go/sdk/azidentity v1.15.0
	github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v9 v9.0.1
	github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/marketplaceordering/armmarketplaceordering v1.2.0
	github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v12 v12.2.0
	github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources v1.2.0
	github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armsubscriptions v1.3.0
	github.com/SpareCores/sc-keeper-go v0.1.3
	github.com/UpCloudLtd/upcloud-go-api/v8 v8.42.0
	github.com/alibabacloud-go/darabonba-openapi/v2 v2.2.7
	github.com/alibabacloud-go/ecs-20140526/v7 v7.11.9
	github.com/alibabacloud-go/tea v1.5.4
	github.com/alibabacloud-go/vpc-20160428/v7 v7.6.0
	github.com/aliyun/credentials-go v1.4.15
	github.com/apricote/hcloud-upload-image/hcloudimages/v2 v2.0.1
	github.com/aws/aws-sdk-go-v2 v1.51.1
	github.com/aws/aws-sdk-go-v2/config v1.34.2
	github.com/aws/aws-sdk-go-v2/service/ec2 v1.356.1
	github.com/aws/aws-sdk-go-v2/service/servicequotas v1.45.2
	github.com/aws/smithy-go v1.31.2
	github.com/awslabs/operatorpkg v0.0.0-20261002163259-5e8ed3699dea
	github.com/coreos/butane v0.29.0
	github.com/go-logr/logr v1.4.4
	github.com/gophercloud/gophercloud/v2 v2.16.0
	github.com/hetznercloud/hcloud-go/v2 v2.54.0
	github.com/oracle/oci-go-sdk/v65 v65.134.0
	github.com/prometheus/client_golang v1.25.0
	github.com/samber/lo v1.53.0
	github.com/stretchr/testify v1.12.1
	github.com/vultr/govultr/v3 v3.35.1
	golang.org/x/crypto v0.61.0
	golang.org/x/oauth2 v0.38.0
	golang.org/x/time v0.16.0
	google.golang.org/api v0.319.0
	google.golang.org/protobuf v1.36.12
	k8s.io/api v0.36.8
	k8s.io/apiextensions-apiserver v0.36.8
	k8s.io/apimachinery v0.36.8
	k8s.io/client-go v0.36.8
	k8s.io/utils v0.0.0-20260626114624-be93311217bd
	sigs.k8s.io/controller-runtime v0.24.1
	sigs.k8s.io/karpenter v1.15.1
	sigs.k8s.io/yaml v1.6.0
)

// Needed for a configurable NodeClaim registration timeout (--registration-timeout,
// REGISTRATION_TIMEOUT). Drop this replace once kubernetes-sigs/karpenter#3478
// (issue #357) ships in a Karpenter release SCarpenter uses; if upstream lands a
// different shape, adapt SCarpenter to it.
replace sigs.k8s.io/karpenter => github.com/SpareCores/karpenter v1.15.1-sc.1

require (
	cel.dev/expr v0.25.3 // indirect
	cloud.google.com/go/auth v0.24.7 // indirect
	cloud.google.com/go/auth/oauth2adapt v0.3.1 // indirect
	cloud.google.com/go/compute/metadata v0.10.0 // indirect
	github.com/Azure/azure-sdk-for-go/sdk/internal v1.13.1 // indirect
	github.com/AzureAD/microsoft-authentication-library-for-go v1.10.1 // indirect
	github.com/UpCloudLtd/httplog v0.0.0-20260624214043-23b0cab8e085 // indirect
	github.com/alibabacloud-go/alibabacloud-gateway-pop v0.0.8 // indirect
	github.com/alibabacloud-go/alibabacloud-gateway-spi v0.0.5 // indirect
	github.com/alibabacloud-go/darabonba-array v0.1.0 // indirect
	github.com/alibabacloud-go/darabonba-encode-util v0.0.2 // indirect
	github.com/alibabacloud-go/darabonba-map v0.0.2 // indirect
	github.com/alibabacloud-go/darabonba-signature-util v0.0.7 // indirect
	github.com/alibabacloud-go/darabonba-string v1.0.2 // indirect
	github.com/alibabacloud-go/debug v1.0.1 // indirect
	github.com/alibabacloud-go/endpoint-util v1.1.0 // indirect
	github.com/alibabacloud-go/openapi-util v0.1.1 // indirect
	github.com/alibabacloud-go/tea-utils/v2 v2.0.10 // indirect
	github.com/antlr4-go/antlr/v4 v4.13.1 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.22.2 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.16 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.19 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.19 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.19 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.31 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.19 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.16.2 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.41.2 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.46.2 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.57.2 // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/blang/semver/v4 v4.0.0 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/clarketm/json v1.17.1 // indirect
	github.com/clbanning/mxj/v2 v2.7.0 // indirect
	github.com/coreos/go-json v0.0.0-20230131223807-18775e0fb4fb // indirect
	github.com/coreos/go-semver v0.3.1 // indirect
	github.com/coreos/go-systemd/v22 v22.7.0 // indirect
	github.com/coreos/ignition/v2 v2.26.0 // indirect
	github.com/coreos/vcontext v0.0.0-20230201181013-d72178a18687 // indirect
	github.com/davecgh/go-spew v1.1.2-0.20180830191138-d8f796af33cc // indirect
	github.com/emicklei/go-restful/v3 v3.13.0 // indirect
	github.com/evanphx/json-patch/v5 v5.9.11 // indirect
	github.com/felixge/httpsnoop v1.1.0 // indirect
	github.com/fsnotify/fsnotify v1.9.0 // indirect
	github.com/fxamacker/cbor/v2 v2.9.2 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/go-logr/zapr v1.3.0 // indirect
	github.com/go-openapi/jsonpointer v1.0.0 // indirect
	github.com/go-openapi/jsonreference v1.0.0 // indirect
	github.com/go-openapi/swag v0.27.1 // indirect
	github.com/go-openapi/swag/cmdutils v0.27.1 // indirect
	github.com/go-openapi/swag/conv v0.27.1 // indirect
	github.com/go-openapi/swag/fileutils v0.27.1 // indirect
	github.com/go-openapi/swag/jsonutils v0.27.1 // indirect
	github.com/go-openapi/swag/loading v0.27.1 // indirect
	github.com/go-openapi/swag/mangling v0.27.1 // indirect
	github.com/go-openapi/swag/netutils v0.27.1 // indirect
	github.com/go-openapi/swag/pools v0.27.1 // indirect
	github.com/go-openapi/swag/stringutils v0.27.1 // indirect
	github.com/go-openapi/swag/typeutils v0.27.1 // indirect
	github.com/go-openapi/swag/yamlutils v0.27.1 // indirect
	github.com/gofrs/flock v0.10.0 // indirect
	github.com/golang-jwt/jwt/v5 v5.4.0 // indirect
	github.com/google/cel-go v0.29.2 // indirect
	github.com/google/gnostic-models v0.7.1 // indirect
	github.com/google/go-querystring v1.2.0 // indirect
	github.com/google/s2a-go v0.1.11 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/googleapis/enterprise-certificate-proxy v0.3.26 // indirect
	github.com/googleapis/gax-go/v2 v2.27.1 // indirect
	github.com/gorilla/websocket v1.5.4-0.20250319132907-e064f32e3674 // indirect
	github.com/hashicorp/go-cleanhttp v0.5.2 // indirect
	github.com/hashicorp/go-retryablehttp v0.7.8 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/json-iterator/go v1.1.12 // indirect
	github.com/kylelemons/godebug v1.1.0 // indirect
	github.com/mitchellh/hashstructure/v2 v2.0.2 // indirect
	github.com/modern-go/concurrent v0.0.0-20180306012644-bacd9c7ef1dd // indirect
	github.com/modern-go/reflect2 v1.0.3-0.20250322232337-35a7c28c31ee // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/patrickmn/go-cache v2.1.0+incompatible // indirect
	github.com/pkg/browser v0.0.0-20240102092130-5ac0b6a4141c // indirect
	github.com/pmezard/go-difflib v1.0.1-0.20181226105442-5d4384ee4fb2 // indirect
	github.com/prometheus/client_model v0.6.3 // indirect
	github.com/prometheus/common v0.72.0 // indirect
	github.com/prometheus/procfs v0.22.0 // indirect
	github.com/robfig/cron/v3 v3.0.1 // indirect
	github.com/sony/gobreaker/v2 v2.4.0 // indirect
	github.com/spf13/cobra v1.10.2 // indirect
	github.com/spf13/pflag v1.0.10 // indirect
	github.com/tjfoc/gmsm v1.4.1 // indirect
	github.com/vincent-petithory/dataurl v1.0.0 // indirect
	github.com/x448/float16 v0.8.4 // indirect
	github.com/youmark/pkcs8 v0.0.0-20240726163527-a2c0da244d78 // indirect
	go.opentelemetry.io/auto/sdk v1.2.2 // indirect
	go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.72.0 // indirect
	go.opentelemetry.io/otel v1.48.0 // indirect
	go.opentelemetry.io/otel/log v1.48.0 // indirect
	go.opentelemetry.io/otel/metric v1.48.0 // indirect
	go.opentelemetry.io/otel/sdk/metric v1.48.0 // indirect
	go.opentelemetry.io/otel/trace v1.48.0 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	go.uber.org/zap v1.28.0 // indirect
	go.yaml.in/yaml/v2 v2.4.4 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/exp v0.0.0-20260410095643-746e56fc9e2f // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/term v0.49.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	gomodules.xyz/jsonpatch/v2 v2.5.0 // indirect
	google.golang.org/genproto v0.0.0-20261123191846-1e707ab9fbc2 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20261208174415-ec42e8b014cb // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261208174415-ec42e8b014cb // indirect
	google.golang.org/grpc v1.86.0 // indirect
	gopkg.in/evanphx/json-patch.v4 v4.13.0 // indirect
	gopkg.in/inf.v0 v0.9.1 // indirect
	gopkg.in/ini.v1 v1.67.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
	k8s.io/apiserver v0.36.8 // indirect
	k8s.io/autoscaler/vertical-pod-autoscaler v1.7.0 // indirect
	k8s.io/cloud-provider v0.35.0 // indirect
	k8s.io/component-base v0.36.8 // indirect
	k8s.io/component-helpers v0.35.0 // indirect
	k8s.io/csi-translation-lib v0.35.0 // indirect
	k8s.io/dynamic-resource-allocation v0.35.0 // indirect
	k8s.io/klog/v2 v2.140.0 // indirect
	k8s.io/kube-openapi v0.0.0-20260721132016-d427ff9ee9ad // indirect
	sigs.k8s.io/json v0.0.0-20250730193827-2d320260d730 // indirect
	sigs.k8s.io/randfill v1.0.0 // indirect
	sigs.k8s.io/structured-merge-diff/v6 v6.4.2 // indirect
)
