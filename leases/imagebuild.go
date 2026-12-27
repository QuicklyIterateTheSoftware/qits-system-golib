package leases

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// SharedImageBuild is what BeginImageBuild answers: where an image build inside
// a RELEASE lease finds its node's shared builder (qits-5338). It is not
// ImageBuild, the spec of an IMAGE_BUILD lease, which is a build of its own.
type SharedImageBuild struct {
	// Address is the shared builder's, "tcp://…". "" when it cannot be had:
	// build with the request's own builder.
	Address string `json:"address"`
	// Detail says why there is no Address; "" for none.
	Detail string `json:"detail"`
}

// The shared builder's refusal codes (qits-5338).
const (
	CodeImageBuildRefused        = "IMAGE_BUILD_REFUSED"        // 409: the runner cannot take the build now; wait and ask again
	CodeSharedBuilderUnsupported = "SHARED_BUILDER_UNSUPPORTED" // 409: the target's runner does not report sharedBuilder
)

// BeginImageBuild asks for the shared builder of the node a RUNNING RELEASE
// lease is on, for one build of image inside that lease (PUT
// /leases/{id}/image-builds/{buildId}). buildID is the caller's own (see
// CheckImageBuildID): asked again for a build that has begun and not ended, it
// answers the address again. End every build with EndImageBuild, also one whose
// answer was lost. Refusals, as a *Refused: 400; 403 NOT_YOUR_LEASE; 404; 409
// NOT_A_RELEASE_LEASE, LEASE_NOT_RUNNING, IMAGE_BUILD_REFUSED (wait and ask
// again), SHARED_BUILDER_UNSUPPORTED, TARGET_UNAVAILABLE; 502; 504. A
// qits-system older than qits-5338 answers 404 or 405 without a code.
func (c *Client) BeginImageBuild(ctx context.Context, leaseID, buildID, image string) (SharedImageBuild, error) {
	if err := checkImageBuild(leaseID, buildID); err != nil {
		return SharedImageBuild{}, err
	}
	if strings.TrimSpace(image) == "" {
		return SharedImageBuild{}, errors.New("leases: an image build names its image")
	}
	body := struct {
		Image string `json:"image"`
	}{image}
	var b SharedImageBuild
	_, err := c.do(ctx, "begin image build "+buildID+" in lease "+leaseID, http.MethodPut, imageBuild(leaseID, buildID), nil, body, &b, http.StatusOK)
	if err != nil {
		return SharedImageBuild{}, err
	}
	return b, nil
}

// EndImageBuild says a build begun with BeginImageBuild is over (DELETE
// /leases/{id}/image-builds/{buildId}). It is idempotent, for a build the
// runner does not know and for a lease that ENDED too, so repeat it until it
// returns nil. Refusals, as a *Refused: 403 NOT_YOUR_LEASE; 404, no such lease;
// 409 TARGET_UNAVAILABLE, SHARED_BUILDER_UNSUPPORTED; 502; 504.
func (c *Client) EndImageBuild(ctx context.Context, leaseID, buildID string) error {
	if err := checkImageBuild(leaseID, buildID); err != nil {
		return err
	}
	_, err := c.do(ctx, "end image build "+buildID+" in lease "+leaseID, http.MethodDelete, imageBuild(leaseID, buildID), nil, nil, nil, http.StatusNoContent)
	return err
}

// imageBuildID is an image build's id as qits-system takes it.
var imageBuildID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// CheckImageBuildID refuses a build id qits-system would answer 400: 1 to 128
// of A-Z, a-z, 0-9, '.', '_' and '-'. It refuses "." and ".." too, which are
// no path segments of their own.
func CheckImageBuildID(id string) error {
	if !imageBuildID.MatchString(id) || id == "." || id == ".." {
		return fmt.Errorf("leases: an image build's id is 1 to 128 of [A-Za-z0-9._-], not %q", id)
	}
	return nil
}

func checkImageBuild(leaseID, buildID string) error {
	if strings.TrimSpace(leaseID) == "" {
		return errors.New("leases: an image build names its lease")
	}
	return CheckImageBuildID(buildID)
}

func imageBuild(leaseID, buildID string) string {
	return "/leases/" + url.PathEscape(leaseID) + "/image-builds/" + url.PathEscape(buildID)
}
