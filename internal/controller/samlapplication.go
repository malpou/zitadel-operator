package controller

import (
	"context"
	"errors"
	"fmt"

	applicationv2 "github.com/zitadel/zitadel-go/v3/pkg/client/zitadel/application/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/malpou/zitadel-operator/api/v1alpha1"
)

var errNotSAML = errors.New("application exists but is not a SAML application")

type samlApplicationSyncer struct {
	kube client.Client
	z    Clients
}

func (s *samlApplicationSyncer) sync(ctx context.Context, app *v1alpha1.SAMLApplication) error {
	projectID, err := projectID(ctx, s.kube, app.Namespace, app.Spec.ProjectRef)
	if err != nil {
		return err
	}
	if err = ensureID(ctx, &app.Status.Status,
		func(ctx context.Context) (string, error) {
			return findApplication(ctx, s.z.Application, projectID, app.Spec.Name)
		},
		func(ctx context.Context) (string, error) {
			resp, cerr := s.z.Application.CreateApplication(ctx, &applicationv2.CreateApplicationRequest{
				ProjectId: projectID, Name: app.Spec.Name,
				ApplicationType: &applicationv2.CreateApplicationRequest_SamlConfiguration{
					SamlConfiguration: samlConfig(app.Spec),
				},
			})
			if cerr != nil {
				return "", fmt.Errorf("create application: %w", cerr)
			}

			return resp.GetApplicationId(), nil
		},
	); err != nil {
		return err
	}

	got, err := s.z.Application.GetApplication(ctx, &applicationv2.GetApplicationRequest{ApplicationId: app.Status.ID})
	if err != nil {
		if isNotFound(err) {
			app.Status.ID = ""

			return fmt.Errorf("application %q: %w", app.Spec.Name, errVanished)
		}

		return fmt.Errorf("get application: %w", err)
	}
	cur := got.GetApplication().GetSamlConfiguration()
	if cur == nil {
		return errNotSAML
	}
	if upd := updateSAML(app.Status.ID, projectID, got.GetApplication().GetName(), app.Spec, cur); upd != nil {
		if _, err = s.z.Application.UpdateApplication(ctx, upd); err != nil {
			return fmt.Errorf("update application: %w", err)
		}
	}
	setIDPEndpoints(&app.Status, s.z.Domain)

	return nil
}

func (s *samlApplicationSyncer) remove(ctx context.Context, app *v1alpha1.SAMLApplication) error {
	projectID, err := projectID(ctx, s.kube, app.Namespace, app.Spec.ProjectRef)
	if err != nil {
		// Project CR gone or not ready: Zitadel cascades app deletion with the project.
		return nil //nolint:nilerr // a missing parent means the app is already gone or orphaned with it.
	}
	if _, err = s.z.Application.DeleteApplication(ctx, &applicationv2.DeleteApplicationRequest{
		ApplicationId: app.Status.ID, ProjectId: projectID,
	}); err != nil {
		return fmt.Errorf("delete application: %w", err)
	}

	return nil
}

// samlConfig maps the spec onto the create request. The CRD admits exactly
// one of metadataXml and metadataUrl.
func samlConfig(spec v1alpha1.SAMLApplicationSpec) *applicationv2.CreateSAMLApplicationRequest {
	if spec.MetadataURL != "" {
		return &applicationv2.CreateSAMLApplicationRequest{
			Metadata: &applicationv2.CreateSAMLApplicationRequest_MetadataUrl{MetadataUrl: spec.MetadataURL},
		}
	}

	return &applicationv2.CreateSAMLApplicationRequest{
		Metadata: &applicationv2.CreateSAMLApplicationRequest_MetadataXml{MetadataXml: []byte(spec.MetadataXML)},
	}
}

// samlEqual compares the spec with what Zitadel holds. Zitadel keeps the URL
// and the XML it fetched from it, so a URL spec compares the URL only: a
// change behind the same URL is not picked up until the URL changes.
func samlEqual(spec v1alpha1.SAMLApplicationSpec, cur *applicationv2.SAMLConfiguration) bool {
	if spec.MetadataURL != "" {
		return cur.GetMetadataUrl() == spec.MetadataURL
	}

	return cur.GetMetadataUrl() == "" && string(cur.GetMetadataXml()) == spec.MetadataXML
}

// updateSAML builds the update for an existing application, or nil when it
// already matches. Name and metadata go in only when they change: Zitadel
// refuses an update that changes nothing (Errors.NoChangesFound), and a
// rename to the current name (COMMAND-2m8vx).
func updateSAML(
	id, projectID, curName string, spec v1alpha1.SAMLApplicationSpec, cur *applicationv2.SAMLConfiguration,
) *applicationv2.UpdateApplicationRequest {
	rename := curName != spec.Name
	metadata := !samlEqual(spec, cur)
	if !rename && !metadata {
		return nil
	}
	upd := &applicationv2.UpdateApplicationRequest{ApplicationId: id, ProjectId: projectID}
	if rename {
		upd.Name = spec.Name
	}
	if metadata {
		cfg := &applicationv2.UpdateSAMLApplicationConfigurationRequest{
			Metadata: &applicationv2.UpdateSAMLApplicationConfigurationRequest_MetadataXml{
				MetadataXml: []byte(spec.MetadataXML),
			},
		}
		if spec.MetadataURL != "" {
			cfg.Metadata = &applicationv2.UpdateSAMLApplicationConfigurationRequest_MetadataUrl{
				MetadataUrl: spec.MetadataURL,
			}
		}
		upd.ApplicationType = &applicationv2.UpdateApplicationRequest_SamlConfiguration{SamlConfiguration: cfg}
	}

	return upd
}

// setIDPEndpoints fills in Zitadel's SAML identity provider endpoints, the
// same for every app on the instance.
func setIDPEndpoints(st *v1alpha1.SAMLApplicationStatus, domain string) {
	base := "https://" + domain + "/saml/v2/"
	st.EntityID = base + "metadata"
	st.MetadataURL = base + "metadata"
	st.SSOURL = base + "SSO"
	st.CertificateURL = base + "certificate"
}
