package controller_test

import (
	"context"
	"errors"
	"testing"

	applicationv2 "github.com/zitadel/zitadel-go/v3/pkg/client/zitadel/application/v2"
	"google.golang.org/grpc"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/malpou/zitadel-operator/api/v1alpha1"
	"github.com/malpou/zitadel-operator/internal/controller"
)

const proboMetadataURL = "https://probo.example.com/api/connect/v1/saml/2.0/metadata"

// fakeApplications holds one application and records every write.
type fakeApplications struct {
	applicationv2.ApplicationServiceClient

	app     *applicationv2.Application
	creates []*applicationv2.CreateApplicationRequest
	updates []*applicationv2.UpdateApplicationRequest
}

func (f *fakeApplications) ListApplications(
	_ context.Context, in *applicationv2.ListApplicationsRequest, _ ...grpc.CallOption,
) (*applicationv2.ListApplicationsResponse, error) {
	resp := &applicationv2.ListApplicationsResponse{}
	for _, flt := range in.GetFilters() {
		if n := flt.GetNameFilter(); n != nil && f.app != nil && f.app.GetName() == n.GetName() {
			resp.Applications = []*applicationv2.Application{f.app}
		}
	}

	return resp, nil
}

func (f *fakeApplications) CreateApplication(
	_ context.Context, in *applicationv2.CreateApplicationRequest, _ ...grpc.CallOption,
) (*applicationv2.CreateApplicationResponse, error) {
	f.creates = append(f.creates, in)
	saml := in.GetSamlConfiguration()
	f.app = &applicationv2.Application{
		ApplicationId: "app1", Name: in.GetName(),
		Configuration: &applicationv2.Application_SamlConfiguration{SamlConfiguration: &applicationv2.SAMLConfiguration{
			MetadataXml: saml.GetMetadataXml(), MetadataUrl: saml.GetMetadataUrl(),
		}},
	}

	return &applicationv2.CreateApplicationResponse{ApplicationId: "app1"}, nil
}

func (f *fakeApplications) GetApplication(
	context.Context, *applicationv2.GetApplicationRequest, ...grpc.CallOption,
) (*applicationv2.GetApplicationResponse, error) {
	return &applicationv2.GetApplicationResponse{Application: f.app}, nil
}

func (f *fakeApplications) UpdateApplication(
	_ context.Context, in *applicationv2.UpdateApplicationRequest, _ ...grpc.CallOption,
) (*applicationv2.UpdateApplicationResponse, error) {
	f.updates = append(f.updates, in)
	if in.GetName() != "" {
		f.app.Name = in.GetName()
	}
	if cfg := in.GetSamlConfiguration(); cfg != nil {
		f.app.Configuration = &applicationv2.Application_SamlConfiguration{
			SamlConfiguration: &applicationv2.SAMLConfiguration{
				MetadataXml: cfg.GetMetadataXml(), MetadataUrl: cfg.GetMetadataUrl(),
			},
		}
	}

	return &applicationv2.UpdateApplicationResponse{}, nil
}

// readyProject is a Project CR the SAMLApplication can reference.
func readyProject(t *testing.T) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	p := &v1alpha1.Project{}
	p.Namespace, p.Name = "zitadel-operator", "probo"
	p.Status.ID = "proj1"
	meta.SetStatusCondition(&p.Status.Conditions, metav1.Condition{
		Type: v1alpha1.ConditionReady, Status: metav1.ConditionTrue, Reason: v1alpha1.ReasonSynced,
	})

	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(p).Build()
}

func proboSAML() *v1alpha1.SAMLApplication {
	app := &v1alpha1.SAMLApplication{
		Spec: v1alpha1.SAMLApplicationSpec{Name: "probo-saml", ProjectRef: "probo", MetadataURL: proboMetadataURL},
	}
	app.Namespace, app.Name = "zitadel-operator", "probo-saml"

	return app
}

// TestSAMLApplicationLifecycle: create from a metadata URL, fill in the IdP
// endpoints, leave a matching app alone, then follow a switch to inline XML
// and a rename with one update each.
func TestSAMLApplicationLifecycle(t *testing.T) {
	t.Parallel()
	kube := readyProject(t)
	apps := &fakeApplications{}
	z := controller.Clients{Domain: "auth.example.com", Application: apps}
	app := proboSAML()

	if err := controller.SyncSAMLApplication(t.Context(), kube, z, app); err != nil {
		t.Fatal(err)
	}
	if len(apps.creates) != 1 || apps.creates[0].GetProjectId() != "proj1" ||
		apps.creates[0].GetSamlConfiguration().GetMetadataUrl() != proboMetadataURL {
		t.Fatalf("creates %v", apps.creates)
	}
	want := v1alpha1.SAMLApplicationStatus{
		ID:             "app1",
		EntityID:       "https://auth.example.com/saml/v2/metadata",
		SSOURL:         "https://auth.example.com/saml/v2/SSO",
		MetadataURL:    "https://auth.example.com/saml/v2/metadata",
		CertificateURL: "https://auth.example.com/saml/v2/certificate",
	}
	if !equality.Semantic.DeepEqual(app.Status, want) {
		t.Fatalf("status %+v", app.Status)
	}

	if err := controller.SyncSAMLApplication(t.Context(), kube, z, app); err != nil {
		t.Fatal(err)
	}
	if len(apps.creates) != 1 || len(apps.updates) != 0 {
		t.Fatalf("matching app written: creates %d updates %v", len(apps.creates), apps.updates)
	}

	app.Spec.MetadataURL, app.Spec.MetadataXML = "", "<EntityDescriptor/>"
	if err := controller.SyncSAMLApplication(t.Context(), kube, z, app); err != nil {
		t.Fatal(err)
	}
	if len(apps.updates) != 1 || apps.updates[0].GetName() != "" ||
		string(apps.updates[0].GetSamlConfiguration().GetMetadataXml()) != "<EntityDescriptor/>" {
		t.Fatalf("metadata switch: %v", apps.updates)
	}

	app.Spec.Name = "probo"
	if err := controller.SyncSAMLApplication(t.Context(), kube, z, app); err != nil {
		t.Fatal(err)
	}
	if len(apps.updates) != 2 || apps.updates[1].GetName() != "probo" ||
		apps.updates[1].GetSamlConfiguration() != nil {
		t.Fatalf("rename must carry the name only: %v", apps.updates)
	}

	if err := controller.SyncSAMLApplication(t.Context(), kube, z, app); err != nil || len(apps.updates) != 2 {
		t.Fatalf("settled app written again: err %v updates %d", err, len(apps.updates))
	}
}

// TestSAMLApplicationAdoptRefusesOIDC: an existing app of the same name is
// adopted, and refused when it is not a SAML app.
func TestSAMLApplicationAdoptRefusesOIDC(t *testing.T) {
	t.Parallel()
	apps := &fakeApplications{app: &applicationv2.Application{
		ApplicationId: "oidc1", Name: "probo-saml",
		Configuration: &applicationv2.Application_OidcConfiguration{
			OidcConfiguration: &applicationv2.OIDCConfiguration{},
		},
	}}
	app := proboSAML()
	err := controller.SyncSAMLApplication(t.Context(), readyProject(t), controller.Clients{Application: apps}, app)
	if !errors.Is(err, controller.ErrNotSAML) || len(apps.creates) != 0 || app.Status.ID != "oidc1" {
		t.Fatalf("err %v creates %d id %q", err, len(apps.creates), app.Status.ID)
	}
}

// TestSAMLApplicationWaitsForProject: no Project CR, no Zitadel call.
func TestSAMLApplicationWaitsForProject(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).Build()
	apps := &fakeApplications{}
	err := controller.SyncSAMLApplication(t.Context(), kube, controller.Clients{Application: apps}, proboSAML())
	if !errors.Is(err, controller.ErrDependency) || len(apps.creates) != 0 {
		t.Fatalf("err %v creates %d", err, len(apps.creates))
	}
}
