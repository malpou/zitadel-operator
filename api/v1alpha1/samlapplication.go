package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// SAMLApplicationSpec mirrors the Terraform provider's zitadel_application_saml.
// Zitadel configures a SAML app from the service provider's metadata, given
// either inline or as a URL Zitadel fetches when the app is created or the URL
// changes.
// +kubebuilder:validation:XValidation:rule="has(self.metadataXml) != has(self.metadataUrl)",message="set exactly one of metadataXml and metadataUrl"
type SAMLApplicationSpec struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// ProjectRef names the Project CR (same namespace) the app belongs to.
	// +kubebuilder:validation:MinLength=1
	ProjectRef string `json:"projectRef"`
	// MetadataXML is the service provider's SAML metadata document.
	// +kubebuilder:validation:MinLength=1
	MetadataXML string `json:"metadataXml,omitempty"`
	// MetadataURL is where Zitadel fetches the service provider's metadata.
	// Zitadel reads it once, at create or when this URL changes, and must be
	// able to reach it without a login in front.
	// +kubebuilder:validation:MinLength=1
	MetadataURL string `json:"metadataUrl,omitempty"`
	// +kubebuilder:default=Delete
	DeletionPolicy DeletionPolicy `json:"deletionPolicy,omitempty"`
}

// SAMLApplicationStatus adds the identity provider values a service provider
// is configured with. They belong to the Zitadel instance, not the app.
type SAMLApplicationStatus struct {
	Status `json:",inline"`

	// EntityID is Zitadel's IdP entity id, the issuer of every assertion.
	EntityID string `json:"entityID,omitempty"`
	// SSOURL is Zitadel's single sign-on endpoint.
	SSOURL string `json:"ssoURL,omitempty"`
	// MetadataURL serves Zitadel's IdP metadata, signing certificate included.
	MetadataURL string `json:"metadataURL,omitempty"`
	// CertificateURL serves Zitadel's SAML signing certificate as PEM.
	CertificateURL string `json:"certificateURL,omitempty"`
}

// SAMLApplication is a SAML service provider in a Project.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="ID",type=string,JSONPath=`.status.id`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
type SAMLApplication struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   SAMLApplicationSpec   `json:"spec"`
	Status SAMLApplicationStatus `json:"status,omitempty"`
}

// CommonStatus implements Object.
func (a *SAMLApplication) CommonStatus() *Status { return &a.Status.Status }

// DeletionPolicy implements Object.
func (a *SAMLApplication) DeletionPolicy() DeletionPolicy { return a.Spec.DeletionPolicy }

// SAMLApplicationList is a list of SAMLApplication.
// +kubebuilder:object:root=true
type SAMLApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []SAMLApplication `json:"items"`
}
