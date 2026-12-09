package services

import (
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/goyourt/yogourt/authorization"
	"github.com/goyourt/yogourt/dairy"
	"github.com/goyourt/yogourt/interfaces"
	"github.com/goyourt/yogourt/services/database"
	"github.com/goyourt/yogourt/services/providers"
	"gorm.io/gorm"
)

func Authenticate(c *gin.Context, currentUser interfaces.Resource) {
	token, err := GetRequestToken(c)
	if err != nil {
		// The reason (missing header, malformed header…) stays server-side:
		// the authorization chain answers generic bodies only, and the
		// internal error strings of the framework must not describe its
		// structure to an anonymous caller (AUTHZ-014).
		log.Printf("authentication refused: %v", err)
		dairy.RespondAndAbort(c, http.StatusUnauthorized, "Unauthorized")
		return
	}

	parsedToken, err := ValidToken(token)
	if err != nil {
		log.Printf("authentication refused: %v", err)
		dairy.RespondAndAbort(c, http.StatusUnauthorized, "Unauthorized")
		return
	}

	subject, err := GetStringClaim(parsedToken, subjectClaim)
	if err != nil {
		log.Printf("authentication refused: %v", err)
		dairy.RespondAndAbort(c, http.StatusUnauthorized, "Unauthorized")
		return
	}

	if err := database.GetOneByIdentity(currentUser, currentUser.PublicIdColumn(), subject); err != nil {
		respondUserLookupFailure(c, err)
		return
	}

	SetAuthenticatedUser(c, currentUser)
}

func SetAuthenticatedUser(c *gin.Context, currentUser interfaces.Resource) {
	setCurrentUser(c, currentUser)
	attachAuthorizationSubject(c, currentUser)
}

// respondUserLookupFailure distinguishes an unknown user (401) from a
// technical database failure (503): an outage must never masquerade as an
// authentication refusal (AUTHZ-014).
func respondUserLookupFailure(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// The subject of a validly signed token has no row: an anonymous
		// caller must not learn that, the body stays the generic refusal.
		log.Printf("authentication refused: no user for the token subject")
		dairy.RespondAndAbort(c, http.StatusUnauthorized, "Unauthorized")
		return
	}
	log.Printf("authentication unavailable: %v", err)
	dairy.RespondServiceUnavailable(c)
}

func setCurrentUser(c *gin.Context, currentUser any) {
	c.Set(providers.ContextCurrentUser, currentUser)
}

// AttachSubject binds the authorization subject to the request context,
// making it visible to the RBAC middleware and to the Context authorization
// helpers. Applications with their own authentication call it after a
// successful login.
func AttachSubject(c *gin.Context, subject authorization.Subject) {
	c.Request = c.Request.WithContext(authorization.WithSubject(c.Request.Context(), subject))
}

// attachAuthorizationSubject derives the authorization subject from the
// authenticated user and attaches it to the request context. A user model
// implementing authorization.SubjectResolver controls its own subject;
// otherwise the subject carries the public id as identity, plus the internal
// id as attribute when the model can act as an audit actor.
func attachAuthorizationSubject(c *gin.Context, currentUser interfaces.Resource) {
	if resolver, ok := currentUser.(authorization.SubjectResolver); ok {
		AttachSubject(c, resolver.AuthorizationSubject())
		return
	}

	publicId := currentUser.GetPublicId()
	if publicId == "" {
		return
	}
	subject := authorization.Subject{ID: publicId}
	if provider, ok := currentUser.(interfaces.AuditActorProvider); ok {
		if id, ok := provider.AuditActorID(); ok {
			subject.Attributes = map[string]any{"internal_id": id}
		}
	}
	AttachSubject(c, subject)
}
