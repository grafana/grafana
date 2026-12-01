package folders

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apiserver/pkg/endpoints/handlers/responsewriters"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	authlib "github.com/grafana/authlib/types"
	folders "github.com/grafana/grafana/apps/folder/pkg/apis/folder/v1"
	"github.com/grafana/grafana/pkg/apimachinery/identity"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	grafanarest "github.com/grafana/grafana/pkg/apiserver/rest"
	"github.com/grafana/grafana/pkg/services/accesscontrol"
	"github.com/grafana/grafana/pkg/services/dashboards"
	"github.com/grafana/grafana/pkg/services/folder"
	"github.com/grafana/grafana/pkg/services/user"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/federated"
	"github.com/grafana/grafana/pkg/storage/unified/resource"
	"github.com/grafana/grafana/pkg/storage/unified/resourcepb"
)

func TestValidateCreate(t *testing.T) {
	tests := []struct {
		name           string
		folder         *folders.Folder
		mockFolders    map[string]*folders.Folder
		expectedErr    error
		maxDepth       int  // defaults to 5 unless set
		serviceAccount bool // the requester is a service account
	}{
		{
			name: "ok",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "p1",
					Annotations: map[string]string{"grafana.app/folder": "p2"},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			mockFolders: map[string]*folders.Folder{
				"p2": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "p2",
						Annotations: map[string]string{"grafana.app/folder": "p3"},
					},
					Spec: folders.FolderSpec{
						Title: "p2 title",
					},
				},
				"p3": {
					ObjectMeta: metav1.ObjectMeta{
						Name: "p3",
					},
					Spec: folders.FolderSpec{
						Title: "p3 title",
					},
				},
			},
		},
		{
			name: "reserved name - general",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: folder.GeneralFolderUID,
				},
			},
			expectedErr: folder.ErrInvalidUID,
		},
		{
			name: "reserved name - sharedwithme",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: folder.SharedWithMeFolderUID,
				},
			},
			expectedErr: folder.ErrInvalidUID,
		},
		{
			name: "empty title rejected",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "abc"},
				Spec:       folders.FolderSpec{Title: ""},
			},
			expectedErr: folder.ErrTitleEmpty,
		},
		{
			name: "whitespace-only title rejected after trim",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "abc"},
				Spec:       folders.FolderSpec{Title: "   \t  "},
			},
			expectedErr: folder.ErrTitleEmpty,
		},
		{
			name: "root parent annotation - empty",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "p1",
					Annotations: map[string]string{"grafana.app/folder": ""},
				},
				Spec: folders.FolderSpec{Title: "ok"},
			},
		},
		{
			name: "root parent annotation - general",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "p1",
					Annotations: map[string]string{"grafana.app/folder": folder.GeneralFolderUID},
				},
				Spec: folders.FolderSpec{Title: "ok"},
			},
		},
		{
			name: "too long",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "a0123456789012345678901234567890123456789", // longer than 40
				},
			},
			expectedErr: dashboards.ErrDashboardUidTooLong,
		},
		{
			name: "bad name",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "hello world", // not a-z|0-9,
				},
			},
			expectedErr: dashboards.ErrDashboardInvalidUid,
		},
		{
			name: "can not be a parent of yourself",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "p1",
					Annotations: map[string]string{"grafana.app/folder": "p1"},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			expectedErr: folder.ErrFolderCannotBeParentOfItself,
		},
		{
			name: "error to create a folder inside the k6 folder",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: accesscontrol.K6FolderUID},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			mockFolders: map[string]*folders.Folder{
				accesscontrol.K6FolderUID: {
					ObjectMeta: metav1.ObjectMeta{
						Name: accesscontrol.K6FolderUID,
					},
					Spec: folders.FolderSpec{
						Title: "k6",
					},
				},
			},
			expectedErr: folder.ErrFolderCannotBeCreatedInK6,
		},
		{
			name: "error to create a folder under an existing descendant of the k6 folder",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: "legacy-k6-child"},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			mockFolders: map[string]*folders.Folder{
				"legacy-k6-child": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "legacy-k6-child",
						Annotations: map[string]string{utils.AnnoKeyFolder: accesscontrol.K6FolderUID},
					},
					Spec: folders.FolderSpec{
						Title: "created before k6 was restricted",
					},
				},
				accesscontrol.K6FolderUID: {
					ObjectMeta: metav1.ObjectMeta{
						Name: accesscontrol.K6FolderUID,
					},
					Spec: folders.FolderSpec{
						Title: "k6",
					},
				},
			},
			expectedErr: folder.ErrFolderCannotBeCreatedInK6,
		},
		{
			name: "service account can create a folder inside the k6 folder",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: accesscontrol.K6FolderUID},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			mockFolders: map[string]*folders.Folder{
				accesscontrol.K6FolderUID: {
					ObjectMeta: metav1.ObjectMeta{
						Name: accesscontrol.K6FolderUID,
					},
					Spec: folders.FolderSpec{
						Title: "k6",
					},
				},
			},
			serviceAccount: true,
		},
		{
			name: "service account can create a folder deeper in the k6 tree",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: "k6-child"},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			mockFolders: map[string]*folders.Folder{
				"k6-child": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "k6-child",
						Annotations: map[string]string{utils.AnnoKeyFolder: accesscontrol.K6FolderUID},
					},
					Spec: folders.FolderSpec{
						Title: "k6 child",
					},
				},
				accesscontrol.K6FolderUID: {
					ObjectMeta: metav1.ObjectMeta{
						Name: accesscontrol.K6FolderUID,
					},
					Spec: folders.FolderSpec{
						Title: "k6",
					},
				},
			},
			serviceAccount: true,
		},
		{
			name: "the k6 folder itself can be created at root",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: accesscontrol.K6FolderUID,
				},
				Spec: folders.FolderSpec{
					Title: "k6",
				},
			},
		},
		{
			name: "can not create a tree that is too deep",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "p1",
					Annotations: map[string]string{"grafana.app/folder": "p2"},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			mockFolders: map[string]*folders.Folder{
				"p2": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "p2",
						Annotations: map[string]string{"grafana.app/folder": "p3"},
					},
					Spec: folders.FolderSpec{
						Title: "p2 title",
					},
				},
				"p3": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "p3",
						Annotations: map[string]string{"grafana.app/folder": "p4"},
					},
					Spec: folders.FolderSpec{
						Title: "p3 title",
					},
				},
				"p4": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "p4",
						Annotations: map[string]string{"grafana.app/folder": folder.GeneralFolderUID},
					},
					Spec: folders.FolderSpec{
						Title: "p4 title",
					},
				},
				folder.GeneralFolderUID: {
					ObjectMeta: metav1.ObjectMeta{
						Name: folder.GeneralFolderUID,
					},
					Spec: folders.FolderSpec{
						Title: "General",
					},
				},
			},
			maxDepth:    2,
			expectedErr: folder.ErrMaximumDepthReached,
		},
		{
			name: "can create a folder in max depth",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "5",
					Annotations: map[string]string{"grafana.app/folder": "4"},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			mockFolders: map[string]*folders.Folder{
				"4": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "4",
						Annotations: map[string]string{"grafana.app/folder": "3"},
					},
					Spec: folders.FolderSpec{
						Title: "4 title",
					},
				},
				"3": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "3",
						Annotations: map[string]string{"grafana.app/folder": "2"},
					},
					Spec: folders.FolderSpec{
						Title: "3 title",
					},
				},
				"2": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "2",
						Annotations: map[string]string{"grafana.app/folder": "1"},
					},
					Spec: folders.FolderSpec{
						Title: "2 title",
					},
				},
				"1": {
					ObjectMeta: metav1.ObjectMeta{
						Name: "1",
					},
					Spec: folders.FolderSpec{
						Title: "1 title",
					},
				},
			},
			maxDepth: setting.NewCfg().MaxNestedFolderDepth,
		},
		{
			name: "title is reserved name General",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "abc123",
				},
				Spec: folders.FolderSpec{
					Title: "General",
				},
			},
			expectedErr: folder.ErrNameExists,
		},
		{
			name: "title is reserved name General case insensitive",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "abc123",
				},
				Spec: folders.FolderSpec{
					Title: "GENERAL",
				},
			},
			expectedErr: folder.ErrNameExists,
		},
		{
			name: "title is reserved name General with surrounding whitespace",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "abc123",
				},
				Spec: folders.FolderSpec{
					Title: "  General  ",
				},
			},
			expectedErr: folder.ErrNameExists,
		},
		{
			name: "title General is allowed in a nested folder",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "abc123",
					Annotations: map[string]string{"grafana.app/folder": "p1"},
				},
				Spec: folders.FolderSpec{Title: "General"},
			},
			mockFolders: map[string]*folders.Folder{
				"p1": {
					ObjectMeta: metav1.ObjectMeta{Name: "p1"},
					Spec:       folders.FolderSpec{Title: "p1 title"},
				},
			},
		},
		{
			name: "title General is rejected under the general root annotation",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "abc123",
					Annotations: map[string]string{"grafana.app/folder": folder.GeneralFolderUID},
				},
				Spec: folders.FolderSpec{Title: "General"},
			},
			expectedErr: folder.ErrNameExists,
		},
		{
			name: "cannot create a circular reference",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "3",
					Annotations: map[string]string{"grafana.app/folder": "2"},
				},
				Spec: folders.FolderSpec{
					Title: "some title",
				},
			},
			expectedErr: folder.ErrCyclicReference,
			mockFolders: map[string]*folders.Folder{
				"2": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "2",
						Annotations: map[string]string{"grafana.app/folder": "1"},
					},
					Spec: folders.FolderSpec{
						Title: "2 title",
					},
				},
				"1": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "1",
						Annotations: map[string]string{"grafana.app/folder": "3"},
					},
					Spec: folders.FolderSpec{
						Title: "1 title",
					},
				},
				"3": {
					ObjectMeta: metav1.ObjectMeta{
						Name:        "3",
						Annotations: map[string]string{"grafana.app/folder": folder.GeneralFolderUID},
					},
					Spec: folders.FolderSpec{
						Title: "3 title",
					},
				},
				folder.GeneralFolderUID: {
					ObjectMeta: metav1.ObjectMeta{
						Name: folder.GeneralFolderUID,
					},
					Spec: folders.FolderSpec{
						Title: "General",
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			maxDepth := tt.maxDepth
			if maxDepth == 0 {
				maxDepth = 5
			}

			ctx := request.WithNamespace(t.Context(), "default")
			if tt.serviceAccount {
				ctx = identity.WithRequester(ctx, &user.SignedInUser{UserID: 1, OrgID: 1, IsServiceAccount: true})
			}

			mockStorage := grafanarest.NewMockStorage(t)
			for name, f := range tt.mockFolders {
				f.Name = name
				mockStorage.On("Get", mock.Anything, name, &metav1.GetOptions{}).Return(f, nil).Maybe()
			}

			getter := newCreateParentsGetter(mockStorage)

			err := validateOnCreate(ctx, tt.folder, getter, maxDepth, false)

			if tt.expectedErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.expectedErr)
				require.Contains(t, err.Error(), tt.expectedErr.Error())
			}
		})
	}
}

func TestValidateCreateDetachedAncestors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		brokenAt string
		getErr   error
	}{
		{name: "immediate parent missing", brokenAt: "C", getErr: apierrors.NewNotFound(folders.FolderResourceInfo.GroupResource(), "C")},
		{name: "immediate parent unreadable", brokenAt: "C", getErr: apierrors.NewForbidden(folders.FolderResourceInfo.GroupResource(), "C", errors.New("forbidden"))},
		{name: "grandparent missing", brokenAt: "B", getErr: apierrors.NewNotFound(folders.FolderResourceInfo.GroupResource(), "B")},
		{name: "great-grandparent missing", brokenAt: "A", getErr: apierrors.NewNotFound(folders.FolderResourceInfo.GroupResource(), "A")},
		{name: "full chain readable"},
	} {
		for _, dryRun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dryRun=%t", tc.name, dryRun), func(t *testing.T) {
				storage := grafanarest.NewMockStorage(t)
				parents := map[string]string{"C": "B", "B": "A", "A": folder.GeneralFolderUID}
				for _, name := range []string{"C", "B", "A"} {
					if name == tc.brokenAt {
						storage.On("Get", mock.Anything, name, &metav1.GetOptions{}).Return(nil, tc.getErr).Once()
						break
					}
					storage.On("Get", mock.Anything, name, &metav1.GetOptions{}).Return(&folders.Folder{
						ObjectMeta: metav1.ObjectMeta{Name: name, Annotations: map[string]string{utils.AnnoKeyFolder: parents[name]}},
						Spec:       folders.FolderSpec{Title: name},
					}, nil).Once()
				}

				obj := &folders.Folder{
					ObjectMeta: metav1.ObjectMeta{Name: "new", Annotations: map[string]string{utils.AnnoKeyFolder: "C"}},
					Spec:       folders.FolderSpec{Title: "new"},
				}
				ctx := request.WithNamespace(t.Context(), "default")
				err := validateOnCreate(ctx, obj, newCreateParentsGetter(storage), 5, dryRun)
				if dryRun || tc.brokenAt != "C" {
					require.NoError(t, err)
					return
				}
				require.True(t, apierrors.IsBadRequest(err), "expected BadRequest, got %v", err)
				require.Equal(t, int32(http.StatusBadRequest), responsewriters.ErrorToAPIStatus(err).Code)
				require.ErrorContains(t, err, "C")
			})
		}
	}
}

func TestValidateUpdate(t *testing.T) {
	tests := []struct {
		name         string
		folder       *folders.Folder
		old          *folders.Folder
		parents      *folders.FolderInfoList
		parentsError error
		allFolders   []folders.Folder
		expectedErr  string
		maxDepth     int // defaults to 5 unless set
	}{
		{
			name: "change title",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "changed",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
		},
		{
			name: "title is reserved name General",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "General",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
			expectedErr: "folder.name-exists",
		},
		{
			name: "title General is allowed when renaming a nested folder",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{"grafana.app/folder": "parent"},
				},
				Spec: folders.FolderSpec{Title: "General"},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{"grafana.app/folder": "parent"},
				},
				Spec: folders.FolderSpec{Title: "old title"},
			},
		},
		{
			name: "nested folder titled General cannot be moved to root",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "nnn"},
				Spec:       folders.FolderSpec{Title: "General"},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{"grafana.app/folder": "parent"},
				},
				Spec: folders.FolderSpec{Title: "General"},
			},
			expectedErr: "folder.name-exists",
		},
		{
			name: "title is reserved name General case insensitive",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "GENERAL",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
			expectedErr: "folder.name-exists",
		},
		{
			name: "title is reserved name General with surrounding whitespace",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "  General  ",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
			expectedErr: "folder.name-exists",
		},
		{
			name: "empty title rejected on update",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "nnn"},
				Spec:       folders.FolderSpec{Title: "   "},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "nnn"},
				Spec:       folders.FolderSpec{Title: "old"},
			},
			expectedErr: "folder.title-empty",
		},
		{
			name: "no folder change skips tree validation",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: "same-parent"},
				},
				Spec: folders.FolderSpec{Title: "new title"},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: "same-parent"},
				},
				Spec: folders.FolderSpec{Title: "old title"},
			},
		},
		{
			name: "move to root - empty parent annotation",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: ""},
				},
				Spec: folders.FolderSpec{Title: "new title"},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: "old-parent"},
				},
				Spec: folders.FolderSpec{Title: "old title"},
			},
		},
		{
			name: "move to root - general parent annotation",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: folder.GeneralFolderUID},
				},
				Spec: folders.FolderSpec{Title: "new title"},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: "old-parent"},
				},
				Spec: folders.FolderSpec{Title: "old title"},
			},
		},
		{
			name: "move to root - root parent annotation",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: folder.GeneralFolderUID},
				},
				Spec: folders.FolderSpec{Title: "new title"},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "nnn",
					Annotations: map[string]string{utils.AnnoKeyFolder: "old-parent"},
				},
				Spec: folders.FolderSpec{Title: "old title"},
			},
		},
		{
			name: "error to move into k6 folder",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "k6-app",
					},
				},
				Spec: folders.FolderSpec{
					Title: "changed",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
			expectedErr: "k6 project may not be moved",
		},
		{
			name: "error to move into an existing descendant of the k6 folder",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "legacy-k6-child",
					},
				},
				Spec: folders.FolderSpec{
					Title: "changed",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
				},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
			parents: &folders.FolderInfoList{
				Items: []folders.FolderInfo{
					{Name: accesscontrol.K6FolderUID, Title: "k6"},
					{Name: "legacy-k6-child", Title: "created before k6 was restricted", Parent: accesscontrol.K6FolderUID},
				},
			},
			expectedErr: "[folder.cannot-be-moved-to-k6] k6 project may not be moved",
		},
		{
			name: "error to move a folder out of the k6 tree",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: folder.GeneralFolderUID,
					},
				},
				Spec: folders.FolderSpec{
					Title: "changed",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "nnn",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "legacy-k6-child",
					},
				},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
			// resolved for the source chain, which still runs through k6
			parents: &folders.FolderInfoList{
				Items: []folders.FolderInfo{
					{Name: accesscontrol.K6FolderUID, Title: "k6"},
					{Name: "legacy-k6-child", Title: "created before k6 was restricted", Parent: accesscontrol.K6FolderUID},
				},
			},
			expectedErr: "[folder.bad-request] k6 project may not be moved",
		},
		{
			name: "error to move the k6 folder itself",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "k6-app",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "somewhere",
					},
				},
				Spec: folders.FolderSpec{
					Title: "k6",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "k6-app",
				},
				Spec: folders.FolderSpec{
					Title: "k6",
				},
			},
			expectedErr: "k6 project may not be moved",
		},
		{
			name: "error to move the k6 folder to root",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "k6-app",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: folder.LegacyRootFolderUID, // nolint:staticcheck
					},
				},
				Spec: folders.FolderSpec{
					Title: "k6",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "k6-app",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "somewhere",
					},
				},
				Spec: folders.FolderSpec{
					Title: "k6",
				},
			},
			expectedErr: "k6 project may not be moved",
		},
		{
			name: "no-op update on k6 folder is allowed (title change, parent unchanged)",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "k6-app",
				},
				Spec: folders.FolderSpec{
					Title: "renamed",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "k6-app",
				},
				Spec: folders.FolderSpec{
					Title: "k6",
				},
			},
		},
		{
			name: "can move a folder to max depth",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "4",
					},
				},
				Spec: folders.FolderSpec{
					Title: "changed",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
			parents: &folders.FolderInfoList{
				Items: []folders.FolderInfo{
					{Name: "4", Parent: "3"},
					{Name: "3", Parent: "2"},
					{Name: "2", Parent: "1"},
					{Name: "1", Parent: folder.GeneralFolderUID},
					{Name: folder.GeneralFolderUID},
				},
			},
			maxDepth: 4,
		},
		{
			name: "error when moving exceeds max depth",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "5",
					},
				},
				Spec: folders.FolderSpec{
					Title: "changed",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{},
				Spec: folders.FolderSpec{
					Title: "old title",
				},
			},
			parents: &folders.FolderInfoList{
				Items: []folders.FolderInfo{
					{Name: "5", Parent: "4"},
					{Name: "4", Parent: "3"},
					{Name: "3", Parent: "2"},
					{Name: "2", Parent: "1"},
					{Name: "1", Parent: folder.GeneralFolderUID},
					{Name: folder.GeneralFolderUID},
				},
			},
			maxDepth:    4,
			expectedErr: "[folder.maximum-depth-reached]",
		},
		{
			name: "error when moving folder under its own descendant (direct child)",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "parent",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "child",
					},
				},
				Spec: folders.FolderSpec{
					Title: "parent folder",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "parent",
				},
				Spec: folders.FolderSpec{
					Title: "parent folder",
				},
			},
			// When querying parents of "child", we get the chain: child -> parent -> root
			// This means "parent" is an ancestor of "child", so we can't move "parent" under "child"
			parents: &folders.FolderInfoList{
				Items: []folders.FolderInfo{
					{Name: "child", Parent: "parent"},
					{Name: "parent", Parent: folder.GeneralFolderUID},
					{Name: folder.GeneralFolderUID},
				},
			},
			expectedErr: "cannot move folder under its own descendant",
		},
		{
			name: "error when moving folder under its grandchild",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "grandparent",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "grandchild",
					},
				},
				Spec: folders.FolderSpec{
					Title: "grandparent folder",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "grandparent",
				},
				Spec: folders.FolderSpec{
					Title: "grandparent folder",
				},
			},
			// When querying parents of "grandchild", we get: grandchild -> child -> grandparent -> root
			// This means "grandparent" is in the ancestry, so we can't move it under "grandchild"
			parents: &folders.FolderInfoList{
				Items: []folders.FolderInfo{
					{Name: "grandchild", Parent: "child"},
					{Name: "child", Parent: "grandparent"},
					{Name: "grandparent", Parent: folder.GeneralFolderUID},
					{Name: folder.GeneralFolderUID},
				},
			},
			expectedErr: "cannot move folder under its own descendant",
		},
		{
			name: "error when moving folder from root to level2 with children exceeds max depth",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "folderWithChildren",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "level2",
					},
				},
				Spec: folders.FolderSpec{
					Title: "folder with children",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "folderWithChildren",
				},
				Spec: folders.FolderSpec{
					Title: "folder with children",
				},
			},
			parents: &folders.FolderInfoList{
				Items: []folders.FolderInfo{
					{Name: "level2", Parent: "level1"},
					{Name: "level1", Parent: folder.GeneralFolderUID},
					{Name: folder.GeneralFolderUID},
				},
			},
			allFolders: []folders.Folder{
				{ObjectMeta: metav1.ObjectMeta{Name: "child1", Annotations: map[string]string{utils.AnnoKeyFolder: "folderWithChildren"}}},
				{ObjectMeta: metav1.ObjectMeta{Name: "grandchild1", Annotations: map[string]string{utils.AnnoKeyFolder: "child1"}}},
			},
			maxDepth:    4,
			expectedErr: "[folder.maximum-depth-reached]",
		},
		{
			name: "can move folder from root level to level1 with children when within max depth",
			folder: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "folderWithChildren",
					Annotations: map[string]string{
						utils.AnnoKeyFolder: "level1",
					},
				},
				Spec: folders.FolderSpec{
					Title: "folder with children",
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name: "folderWithChildren",
				},
				Spec: folders.FolderSpec{
					Title: "folder with children",
				},
			},
			parents: &folders.FolderInfoList{
				Items: []folders.FolderInfo{
					{Name: "level1", Parent: folder.GeneralFolderUID},
					{Name: folder.GeneralFolderUID},
				},
			},
			allFolders: []folders.Folder{
				{ObjectMeta: metav1.ObjectMeta{Name: "child1", Annotations: map[string]string{utils.AnnoKeyFolder: "folderWithChildren"}}},
				{ObjectMeta: metav1.ObjectMeta{Name: "grandchild1", Annotations: map[string]string{utils.AnnoKeyFolder: "child1"}}},
			},
			maxDepth: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			maxDepth := tt.maxDepth
			if maxDepth == 0 {
				maxDepth = 5
			}
			m := grafanarest.NewMockStorage(t)
			if tt.parents != nil {
				for _, v := range tt.parents.Items {
					m.On("Get", t.Context(), v.Name, &metav1.GetOptions{}).Return(&folders.Folder{
						ObjectMeta: metav1.ObjectMeta{
							Name: v.Name,
						}, Spec: folders.FolderSpec{
							Title: v.Title,
						},
					}, nil).Maybe()
				}
			}
			for i := range tt.allFolders {
				f := tt.allFolders[i]
				m.On("Get", t.Context(), f.Name, &metav1.GetOptions{}).Return(&f, nil).Maybe()
			}

			err := validateOnUpdate(t.Context(), tt.folder, tt.old, m,
				func(ctx context.Context, folder *folders.Folder) (*folders.FolderInfoList, error) {
					return tt.parents, tt.parentsError
				},
				&mockSearchClient{folders: tt.allFolders},
				nil,
				maxDepth)

			if tt.expectedErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.expectedErr)
			}
		})
	}
}

func TestValidateDelete(t *testing.T) {
	zeroGrace := int64(0)

	tests := []struct {
		name                 string
		folder               *folders.Folder
		searcher             *mockSearchClient
		deleteOptions        *metav1.DeleteOptions
		cascadeDeleteEnabled bool
		expectedErr          string
	}{{
		name: "simple delete",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				// Empty stats
				Stats: []*resourcepb.ResourceStatsResponse_Stats{},
			},
		},
	}, {
		name: "unified library panels are ignored while legacy reports library_elements",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{Group: "dashboard.grafana.app", Resource: "librarypanels", Count: 7},
					{Group: "sql-fallback", Resource: "library_elements", Count: 0},
				},
			},
		},
	}, {
		name: "legacy library elements still block the delete",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{Group: "dashboard.grafana.app", Resource: "librarypanels", Count: 5},
					{Group: "sql-fallback", Resource: "library_elements", Count: 3},
				},
			},
		},
		expectedErr: "folder is not empty, contains 3 library_elements",
	}, {
		name: "unified library panels block the delete when legacy reports nothing",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{Group: "dashboard.grafana.app", Resource: "librarypanels", Count: 2},
				},
			},
		},
		expectedErr: "folder is not empty, contains 2 librarypanels",
	}, {
		name: "external resource links block the delete",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{Group: "externalresource.ext.grafana.app", Resource: "externalresources", Count: 2},
				},
			},
		},
		expectedErr: "folder is not empty, contains 2 externalresources",
	}, {
		name: "stats error - nil response without error",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher:    &mockSearchClient{},
		expectedErr: "folder delete count failed for folder contents: count response did not include stats",
	}, {
		name: "stats error - nil stats",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{},
		},
		expectedErr: "folder delete count failed for folder contents: count response did not include stats",
	}, {
		name: "stats error - search error",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			statsErr: fmt.Errorf("error running stats"),
		},
		expectedErr: "error running stats",
	}, {
		name: "stats error - gRPC status with error result",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			statsErr: mustStatusErr(t, grpccodes.Internal, &resourcepb.ErrorResult{
				Reason:  string(metav1.StatusReasonInternalError),
				Code:    http.StatusInternalServerError,
				Message: "stats unavailable",
			}),
		},
		expectedErr: "stats unavailable",
	}, {
		name: "folder not empty with gracePeriodSeconds=0 is allowed",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "folder.grafana.app",
						Resource: "folders",
						Count:    2,
					},
				},
			},
		},
		deleteOptions:        &metav1.DeleteOptions{GracePeriodSeconds: &zeroGrace},
		cascadeDeleteEnabled: true,
	}, {
		name: "folder not empty with gracePeriodSeconds=0 is blocked when feature is disabled",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "folder.grafana.app",
						Resource: "folders",
						Count:    2,
					},
				},
			},
		},
		deleteOptions:        &metav1.DeleteOptions{GracePeriodSeconds: &zeroGrace},
		cascadeDeleteEnabled: false,
		expectedErr:          "[folder.not-empty]",
	}, {
		name: "finalizer folder not empty with gracePeriodSeconds=0 is allowed when cascade flag is disabled",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nnn",
				Finalizers: []string{folders.CascadeDeleteFinalizer},
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "folder.grafana.app",
						Resource: "folders",
						Count:    2,
					},
				},
			},
		},
		deleteOptions:        &metav1.DeleteOptions{GracePeriodSeconds: &zeroGrace},
		cascadeDeleteEnabled: false,
	}, {
		name: "finalizer folder not empty without gracePeriodSeconds=0 is blocked",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nnn",
				Finalizers: []string{folders.CascadeDeleteFinalizer},
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
						Count:    1,
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}, {
		name: "folder with only another finalizer and gracePeriodSeconds=0 is blocked when cascade flag is disabled",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nnn",
				Finalizers: []string{"example.com/other"},
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
						Count:    1,
					},
				},
			},
		},
		deleteOptions: &metav1.DeleteOptions{GracePeriodSeconds: &zeroGrace},
		expectedErr:   "[folder.not-empty]",
	}, {
		name: "folder not empty - contains dashboards",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
						Count:    10, // not empty
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}, {
		name: "folder not empty - contains variables",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "dashboard.grafana.app",
						Resource: "variables",
						Count:    4, // not empty
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}, {
		name: "folder not empty - contains alertrules",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "alerting.grafana.app",
						Resource: "alertrules",
						Count:    5, // not empty
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}, {
		name: "folder not empty - contains library_elements",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "library.grafana.app",
						Resource: "library_elements",
						Count:    3, // not empty
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}, {
		name: "folder not empty - contains migrated library panels",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "dashboard.grafana.app",
						Resource: "librarypanels",
						Count:    3,
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}, {
		name: "folder not empty - contains folders",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "folder.grafana.app",
						Resource: "folders",
						Count:    2, // not empty
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}, {
		name: "folder not empty - contains recordingrules",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "rules.alerting.grafana.app",
						Resource: "recordingrules",
						Count:    22, // not empty
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}, {
		name: "folder can be deleted when it only contains non-validated resource types",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "playlist.grafana.app",
						Resource: "playlists",
						Count:    10, // has content but not a validated resource type
					},
					{
						Group:    "other.grafana.app",
						Resource: "other",
						Count:    5, // has content but not a validated resource type
					},
				},
			},
		},
	}, {
		name: "folder not empty - mixed resources with validated types",
		folder: &folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name: "nnn",
			},
		},
		searcher: &mockSearchClient{
			stats: &resourcepb.ResourceStatsResponse{
				Stats: []*resourcepb.ResourceStatsResponse_Stats{
					{
						Group:    "folder.grafana.app",
						Resource: "folders",
						Count:    10, // now validated
					},
					{
						Group:    "dashboard.grafana.app",
						Resource: "dashboards",
						Count:    2, // validated and has content
					},
				},
			},
		},
		expectedErr: "[folder.not-empty]",
	}}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateOnDelete(t.Context(), tt.folder, tt.searcher, nil, tt.deleteOptions, tt.cascadeDeleteEnabled, nil)

			if tt.expectedErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.expectedErr)
			}
		})
	}
}

func TestValidateDeleteCountFailureIsSanitized500(t *testing.T) {
	ctx, _, requestSpan := newFolderTrace(t)
	original := errors.New("pq: permission denied for table alert_rule")
	err := validateOnDelete(ctx, &folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "nnn"}}, &mockSearchClient{
		statsErr: &federated.CountError{Resources: []string{"alertrules"}, Err: original},
	}, nil, nil, false, nil)

	var apiStatus apierrors.APIStatus
	require.ErrorAs(t, err, &apiStatus)
	require.Equal(t, int32(500), apiStatus.Status().Code)
	require.Equal(t, "Folder cannot be deleted: could not count alert rules", apiStatus.Status().Message)

	recorded, ok := requestSpan.(sdktrace.ReadOnlySpan)
	require.True(t, ok)
	requireFolderSpanError(t, recorded)
	require.Contains(t, recorded.Status().Description, original.Error())
}

func TestValidateOwnerReferencesOnManagedFolder(t *testing.T) {
	repoAnnotations := map[string]string{utils.AnnoKeyManagerKind: string(utils.ManagerKindRepo)}
	ownerRef := metav1.OwnerReference{APIVersion: "v1", Kind: "ConfigMap", Name: "owner-a", UID: "owner-a-uid"}
	differentOwnerRef := metav1.OwnerReference{APIVersion: "v1", Kind: "ConfigMap", Name: "owner-b", UID: "owner-b-uid"}

	tests := []struct {
		name      string
		obj       *folders.Folder
		old       *folders.Folder
		forbidden bool
	}{
		{
			name: "neither managed - owner refs allowed on create",
			obj: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "f", OwnerReferences: []metav1.OwnerReference{ownerRef}},
			},
		},
		{
			name: "neither managed - owner refs allowed on update",
			obj: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "f", OwnerReferences: []metav1.OwnerReference{ownerRef}},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "f"},
			},
		},
		{
			name: "new managed on create with no owner refs - ok",
			obj: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "f", Annotations: repoAnnotations},
			},
		},
		{
			name: "new managed on create with owner refs - forbidden",
			obj: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "f",
					Annotations:     repoAnnotations,
					OwnerReferences: []metav1.OwnerReference{ownerRef},
				},
			},
			forbidden: true,
		},
		{
			name: "old managed, owner refs unchanged - ok",
			obj: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "f",
					Annotations:     repoAnnotations,
					OwnerReferences: []metav1.OwnerReference{ownerRef},
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "f",
					Annotations:     repoAnnotations,
					OwnerReferences: []metav1.OwnerReference{ownerRef},
				},
			},
		},
		{
			name: "old managed, owner refs added - forbidden",
			obj: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "f",
					Annotations:     repoAnnotations,
					OwnerReferences: []metav1.OwnerReference{ownerRef},
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "f", Annotations: repoAnnotations},
			},
			forbidden: true,
		},
		{
			name: "old managed, owner refs changed - forbidden",
			obj: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "f",
					Annotations:     repoAnnotations,
					OwnerReferences: []metav1.OwnerReference{differentOwnerRef},
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "f",
					Annotations:     repoAnnotations,
					OwnerReferences: []metav1.OwnerReference{ownerRef},
				},
			},
			forbidden: true,
		},
		{
			name: "new object loses managed-by but had owner refs - rejected because old was managed",
			obj: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:            "f",
					OwnerReferences: []metav1.OwnerReference{ownerRef},
				},
			},
			old: &folders.Folder{
				ObjectMeta: metav1.ObjectMeta{Name: "f", Annotations: repoAnnotations},
			},
			forbidden: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateOwnerReferencesOnManagedFolder(tt.obj, tt.old)
			if tt.forbidden {
				require.Error(t, err)
				require.True(t, apierrors.IsForbidden(err), "expected Forbidden, got %T: %v", err, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestGetChildrenBatchPagination(t *testing.T) {
	const namespace = "default"
	const parent = "p1"

	makeFolders := func(n int) []folders.Folder {
		out := make([]folders.Folder, 0, n)
		for i := range n {
			out = append(out, folders.Folder{
				ObjectMeta: metav1.ObjectMeta{
					Name:        fmt.Sprintf("c%d", i),
					Annotations: map[string]string{"grafana.app/folder": parent},
				},
			})
		}
		return out
	}

	t.Run("hasMore true via TotalHits when more pages remain (bleve path)", func(t *testing.T) {
		searcher := &mockSearchClient{folders: makeFolders(5), paginate: true}
		children, hasMore, err := getChildrenBatch(t.Context(), searcher, namespace, []string{parent}, 2, 0)
		require.NoError(t, err)
		require.Len(t, children, 2)
		require.True(t, hasMore)
		require.Equal(t, resourcepb.ResourceSearchRequest_FIELD_VALUES, searcher.lastSearchRequest.ResultFormat)
		require.Equal(t, []string{resource.SEARCH_FIELD_NAME}, searcher.lastSearchRequest.Fields)
	})

	t.Run("hasMore false on the final page", func(t *testing.T) {
		searcher := &mockSearchClient{folders: makeFolders(5), paginate: true}
		children, hasMore, err := getChildrenBatch(t.Context(), searcher, namespace, []string{parent}, 2, 4)
		require.NoError(t, err)
		require.Len(t, children, 1)
		require.False(t, hasMore)
	})

	t.Run("hasMore false when only one page exists and neither signal indicates more", func(t *testing.T) {
		searcher := &mockSearchClient{folders: makeFolders(2), paginate: true}
		children, hasMore, err := getChildrenBatch(t.Context(), searcher, namespace, []string{parent}, 10, 0)
		require.NoError(t, err)
		require.Len(t, children, 2)
		require.False(t, hasMore)
	})
}

func TestCheckSubtreeDepthIteratesAllPages(t *testing.T) {
	// pageSize inside checkSubtreeDepthBatched is 1000, so we need >1000 children
	// under a single parent to force more than one iteration of the pagination loop.
	const namespace = "default"
	const parent = "root"
	const childCount = 1001

	all := make([]folders.Folder, 0, childCount)
	for i := range childCount {
		all = append(all, folders.Folder{
			ObjectMeta: metav1.ObjectMeta{
				Name:        fmt.Sprintf("c%d", i),
				Annotations: map[string]string{"grafana.app/folder": parent},
			},
		})
	}

	searcher := &mockSearchClient{folders: all, paginate: true}
	// remainingDepth is generous and children have no further descendants, so the
	// recursion bottoms out cleanly and we only exercise the sibling pagination loop.
	err := checkSubtreeDepth(t.Context(), searcher, namespace, parent, 10, 20)
	require.NoError(t, err)
	// 1 call for the first 1000 children + 1 call for the final partial page,
	// plus 1 recursive call per page that finds no grandchildren = 4 total.
	require.Equal(t, 4, searcher.searchCalls)
}

var (
	_ resourcepb.ResourceIndexClient = (*mockSearchClient)(nil)
)

// mustStatusErr builds the gRPC status error a unified storage server returns, with the
// ErrorResult attached as a status detail.
func mustStatusErr(t *testing.T, code grpccodes.Code, result *resourcepb.ErrorResult) error {
	t.Helper()
	st, err := grpcstatus.New(code, result.Message).WithDetails(result)
	require.NoError(t, err)
	return st.Err()
}

func TestGetChildrenBatchSearchErrors(t *testing.T) {
	forbidden := &resourcepb.ErrorResult{
		Code:    http.StatusForbidden,
		Reason:  string(metav1.StatusReasonForbidden),
		Message: backendDiagnostic,
		Details: &resourcepb.ErrorDetails{Group: "folder.grafana.app", Kind: "folders"},
	}
	tests := []struct {
		name   string
		err    error
		code   int32
		reason metav1.StatusReason
	}{
		{
			name:   "wrapped gRPC status with details",
			err:    fmt.Errorf("search: %w", mustStatusErr(t, grpccodes.PermissionDenied, forbidden)),
			code:   http.StatusForbidden,
			reason: metav1.StatusReasonForbidden,
		},
		{
			name:   "local cancellation",
			err:    context.Canceled,
			code:   499,
			reason: "ClientClosedRequest",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			searcher := &mockSearchClient{searchErr: tt.err}

			children, hasMore, err := getChildrenBatch(t.Context(), searcher, "default", []string{"parent"}, 10, 0)

			require.Empty(t, children)
			require.False(t, hasMore)
			// Returned to the apiserver, so it must be an unwrapped APIStatus.
			require.IsType(t, &apierrors.StatusError{}, err)
			var statusErr *apierrors.StatusError
			require.ErrorAs(t, err, &statusErr)
			require.Equal(t, tt.code, statusErr.ErrStatus.Code)
			require.Equal(t, tt.reason, statusErr.ErrStatus.Reason)
			require.NotContains(t, statusErr.ErrStatus.Message, backendDiagnostic)
		})
	}
}

type mockSearchClient struct {
	stats    *resourcepb.ResourceStatsResponse
	statsErr error

	// searchErr fails Search with a nil response, as a unified storage server does.
	searchErr error

	folders []folders.Folder

	// pagination controls (opt-in: zero values preserve the original "return everything" behavior)
	paginate bool

	searchCalls       int
	lastSearchRequest *resourcepb.ResourceSearchRequest
	statsRequests     []*resourcepb.ResourceStatsRequest

	// statsFunc, when set, answers GetStats instead of stats and statsErr.
	statsFunc func(*resourcepb.ResourceStatsRequest) *resourcepb.ResourceStatsResponse
}

// GetStats implements resourcepb.ResourceIndexClient.
func (m *mockSearchClient) GetStats(ctx context.Context, in *resourcepb.ResourceStatsRequest, opts ...grpc.CallOption) (*resourcepb.ResourceStatsResponse, error) {
	m.statsRequests = append(m.statsRequests, in)
	if m.statsFunc != nil {
		return m.statsFunc(in), nil
	}
	return m.stats, m.statsErr
}

// Search implements resourcepb.ResourceIndexClient.
func (m *mockSearchClient) Search(ctx context.Context, req *resourcepb.ResourceSearchRequest, opts ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	m.searchCalls++
	m.lastSearchRequest = req
	if m.searchErr != nil {
		return nil, m.searchErr
	}

	// get the list of parents from the search request
	parentSet := make(map[string]bool)
	if req.Options != nil && req.Options.Fields != nil {
		for _, field := range req.Options.Fields {
			if field.Key == "folder" && field.Operator == "in" {
				for _, v := range field.Values {
					parentSet[v] = true
				}
			}
		}
	}

	// find children that match the parent filter
	var rows []*resourcepb.ResourceSearchRow
	for i := range m.folders {
		meta, err := utils.MetaAccessor(&m.folders[i])
		if err != nil {
			continue
		}
		parentUID := meta.GetFolder()
		if parentSet[parentUID] {
			rows = append(rows, &resourcepb.ResourceSearchRow{
				Key: &resourcepb.ResourceKey{Name: m.folders[i].Name},
			})
		}
	}

	if !m.paginate {
		return &resourcepb.ResourceSearchResponse{
			ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
			Rows:         rows,
			TotalHits:    int64(len(rows)),
		}, nil
	}

	total := int64(len(rows))
	offset := min(max(req.Offset, 0), total)
	end := total
	if req.Limit > 0 && offset+req.Limit < end {
		end = offset + req.Limit
	}
	return &resourcepb.ResourceSearchResponse{
		ResultFormat: resourcepb.ResourceSearchRequest_FIELD_VALUES,
		Rows:         rows[offset:end],
		TotalHits:    total,
	}, nil
}

// allow is a single (group, resource, verb, name, folder) tuple the mock
// authlib client treats as Allowed; everything else is denied.
type allow struct{ group, resource, verb, name, folder string }

func TestCheckMoveAccess(t *testing.T) {
	const (
		namespace    = "default"
		orgID        = int64(1)
		sourceUID    = "source"
		oldParentUID = "oldParent"
		newParentUID = "newParent"
	)

	folderGVR := folders.FolderResourceInfo.GroupVersionResource()
	allowFolder := func(verb, name, folderUID string) allow {
		return allow{group: folderGVR.Group, resource: folderGVR.Resource, verb: verb, name: name, folder: folderUID}
	}

	// Common allows: user can update source under its current parent (so the
	// escalation check passes for "update" when present), and can create
	// folders in the new parent (so destination-write passes). Tests override
	// these via additionalAllows / nilClient / no destination-write entry.
	canCreateFolderInNew := allowFolder(utils.VerbCreate, "", newParentUID)
	canUpdateOnSourceUnderOld := allowFolder(utils.VerbUpdate, sourceUID, oldParentUID)
	canUpdateOnSourceUnderNew := allowFolder(utils.VerbUpdate, sourceUID, newParentUID)

	tests := []struct {
		name        string
		newParent   string
		oldParent   string
		nilClient   bool
		allows      []allow
		expectedErr string
	}{
		{
			name:      "nil accessClient is a no-op",
			newParent: newParentUID,
			oldParent: oldParentUID,
			nilClient: true,
		},
		{
			name:      "no create on new parent denies the move",
			newParent: newParentUID,
			oldParent: oldParentUID,
			// no canCreateFolderInNew → destination-write fails
			expectedErr: "folders.forbiddenMove",
		},
		{
			name:      "create on new parent and no extra capabilities is allowed",
			newParent: newParentUID,
			oldParent: oldParentUID,
			allows:    []allow{canCreateFolderInNew},
		},
		{
			name:        "folder verb allowed on source only under new parent is escalation",
			newParent:   newParentUID,
			oldParent:   oldParentUID,
			allows:      []allow{canCreateFolderInNew, canUpdateOnSourceUnderNew},
			expectedErr: "folders.accessEscalation",
		},
		{
			name:      "folder verb allowed on source under both parents is not escalation",
			newParent: newParentUID,
			oldParent: oldParentUID,
			allows:    []allow{canCreateFolderInNew, canUpdateOnSourceUnderNew, canUpdateOnSourceUnderOld},
		},
		{
			name:      "move to root requires create at root",
			newParent: folder.GeneralFolderUID,
			oldParent: oldParentUID,
			allows:    []allow{allowFolder(utils.VerbCreate, "", folder.GeneralFolderUID)},
		},
		{
			// Empty root parent passes through as-is; RBAC applies create-time
			// empty->general itself, so the create probe matches the empty folder.
			name:      "move to empty root: destination-create checked at empty parent",
			newParent: folder.LegacyRootFolderUID, //nolint:staticcheck // exercising the deprecated legacy empty-string root parent is intentional
			oldParent: oldParentUID,
			allows:    []allow{allowFolder(utils.VerbCreate, "", folder.LegacyRootFolderUID)}, //nolint:staticcheck
		},
		{
			name:      "move to empty root detects Editor to Admin escalation",
			newParent: folder.LegacyRootFolderUID, //nolint:staticcheck // exercising the deprecated legacy empty-string root parent is intentional
			oldParent: oldParentUID,
			allows: []allow{
				allowFolder(utils.VerbCreate, "", folder.LegacyRootFolderUID), //nolint:staticcheck
				canUpdateOnSourceUnderOld,
				allowFolder(utils.VerbUpdate, sourceUID, folder.LegacyRootFolderUID),         //nolint:staticcheck
				allowFolder(utils.VerbSetPermissions, sourceUID, folder.LegacyRootFolderUID), //nolint:staticcheck
			},
			expectedErr: "folders.accessEscalation",
		},
		{
			// Regression: a general-scoped setperms grant must NOT inflate the tier
			// of an empty-parent root folder. Old tier is None, so gaining Editor
			// (update) under the new parent is a real None->Editor escalation. The
			// old empty->general normalization masked this as Admin.
			name:      "move from empty root: general grant does not inflate old tier",
			newParent: newParentUID,
			oldParent: folder.LegacyRootFolderUID, //nolint:staticcheck // exercising the deprecated legacy empty-string root parent is intentional
			allows: []allow{
				canCreateFolderInNew,
				allowFolder(utils.VerbSetPermissions, sourceUID, folder.GeneralFolderUID), // scoped to general: intentionally ignored for an empty-parent root folder
				canUpdateOnSourceUnderNew,
			},
			expectedErr: "folders.accessEscalation",
		},
		{
			name:        "move to root denied without create at root",
			newParent:   folder.GeneralFolderUID,
			oldParent:   oldParentUID,
			expectedErr: "folders.forbiddenMove",
		},
		{
			// Tier model: gaining a *different* verb at the same tier is not
			// escalation. Old=update (Editor), new=delete (Editor) → no jump.
			name:      "same-tier verb swap (update→delete) is not escalation",
			newParent: newParentUID,
			oldParent: oldParentUID,
			allows: []allow{
				canCreateFolderInNew,
				allowFolder(utils.VerbUpdate, sourceUID, oldParentUID),
				allowFolder(utils.VerbDelete, sourceUID, newParentUID),
			},
		},
		{
			// Tier model: losing capability at the destination is never
			// escalation. Old=Admin (setperms), new=Editor (update only).
			name:      "tier downgrade Admin→Editor is not escalation",
			newParent: newParentUID,
			oldParent: oldParentUID,
			allows: []allow{
				canCreateFolderInNew,
				allowFolder(utils.VerbSetPermissions, sourceUID, oldParentUID),
				allowFolder(utils.VerbUpdate, sourceUID, newParentUID),
			},
		},
		{
			// Tier model: gaining Admin (setperms) where the user only had
			// Editor (update) before is a tier jump → escalation.
			name:      "tier upgrade Editor→Admin on folder is escalation",
			newParent: newParentUID,
			oldParent: oldParentUID,
			allows: []allow{
				canCreateFolderInNew,
				canUpdateOnSourceUnderOld,
				canUpdateOnSourceUnderNew,
				allowFolder(utils.VerbSetPermissions, sourceUID, newParentUID),
			},
			expectedErr: "folders.accessEscalation",
		},
		{
			// Tier model: gaining View (None → Viewer) is a tier jump on its
			// own → escalation. Catches read-only access gained by the move.
			name:      "tier upgrade None→Viewer is escalation",
			newParent: newParentUID,
			oldParent: oldParentUID,
			allows: []allow{
				canCreateFolderInNew,
				allowFolder(utils.VerbGet, sourceUID, newParentUID),
			},
			expectedErr: "folders.accessEscalation",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := identity.WithRequester(t.Context(), &user.SignedInUser{
				UserID: 1,
				OrgID:  orgID,
			})

			var client authlib.AccessClient
			var mock *mockAccessClient
			if !tt.nilClient {
				mock = newMockAccessClient(tt.allows)
				client = mock
			}

			err := checkMoveAccess(ctx, namespace, sourceUID, tt.oldParent, tt.newParent, client)
			if tt.expectedErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.expectedErr)
			}

			// All access checks must be batched into one BatchCheck round-trip.
			if mock != nil {
				require.Equal(t, 1, mock.batchCheckCall, "expected exactly one BatchCheck call")
				require.Empty(t, mock.badCorrelationID, "correlation IDs must satisfy OpenFGA's regex")
			}
		})
	}

	t.Run("sanitizes BatchCheck transport error", func(t *testing.T) {
		ctx := identity.WithRequester(t.Context(), &user.SignedInUser{UserID: 1, OrgID: orgID})
		mock := newMockAccessClient(nil)
		mock.batchCheckErr = fmt.Errorf("boom")
		err := checkMoveAccess(ctx, namespace, sourceUID, oldParentUID, newParentUID, mock)
		require.True(t, apierrors.IsInternalError(err))
		require.NotContains(t, err.Error(), "boom")
		require.Equal(t, 1, mock.batchCheckCall)
	})

	t.Run("fails closed when BatchCheck omits the write-destination result", func(t *testing.T) {
		ctx := identity.WithRequester(t.Context(), &user.SignedInUser{UserID: 1, OrgID: orgID})
		mock := newMockAccessClient([]allow{canCreateFolderInNew})
		mock.dropResultFor = "writeDest"
		err := checkMoveAccess(ctx, namespace, sourceUID, oldParentUID, newParentUID, mock)
		require.ErrorContains(t, err, "no result for destination write")
	})

	t.Run("fails closed when BatchCheck omits an escalation verb result", func(t *testing.T) {
		ctx := identity.WithRequester(t.Context(), &user.SignedInUser{UserID: 1, OrgID: orgID})
		mock := newMockAccessClient([]allow{canCreateFolderInNew})
		mock.dropResultFor = "newFolder-" + utils.VerbGet
		err := checkMoveAccess(ctx, namespace, sourceUID, oldParentUID, newParentUID, mock)
		require.ErrorContains(t, err, "no result for verb")
	})
}

// correlationIDPattern is the CorrelationId regex enforced by OpenFGA
var correlationIDPattern = regexp.MustCompile(`^[\w\d-]{1,36}$`)

type mockAccessClient struct {
	allowed          map[allow]struct{}
	batchCheckCall   int
	batchCheckErr    error
	dropResultFor    string // CorrelationID to omit from BatchCheckResponse, simulating a bad server
	badCorrelationID string // first CorrelationID seen that OpenFGA would reject
}

func newMockAccessClient(allows []allow) *mockAccessClient {
	m := &mockAccessClient{allowed: make(map[allow]struct{}, len(allows))}
	for _, a := range allows {
		m.allowed[a] = struct{}{}
	}
	return m
}

func (m *mockAccessClient) Check(_ context.Context, _ authlib.AuthInfo, req authlib.CheckRequest, folder string) (authlib.CheckResponse, error) {
	_, ok := m.allowed[allow{group: req.Group, resource: req.Resource, verb: req.Verb, name: req.Name, folder: folder}]
	return authlib.CheckResponse{Allowed: ok, Zookie: authlib.NoopZookie{}}, nil
}

func (m *mockAccessClient) BatchCheck(_ context.Context, _ authlib.AuthInfo, req authlib.BatchCheckRequest) (authlib.BatchCheckResponse, error) {
	m.batchCheckCall++
	if m.batchCheckErr != nil {
		return authlib.BatchCheckResponse{}, m.batchCheckErr
	}
	results := make(map[string]authlib.BatchCheckResult, len(req.Checks))
	for _, c := range req.Checks {
		if m.badCorrelationID == "" && !correlationIDPattern.MatchString(c.CorrelationID) {
			m.badCorrelationID = c.CorrelationID
		}
		if c.CorrelationID == m.dropResultFor {
			continue
		}
		_, ok := m.allowed[allow{group: c.Group, resource: c.Resource, verb: c.Verb, name: c.Name, folder: c.Folder}]
		results[c.CorrelationID] = authlib.BatchCheckResult{Allowed: ok}
	}
	return authlib.BatchCheckResponse{Results: results}, nil
}

func (m *mockAccessClient) Compile(_ context.Context, _ authlib.AuthInfo, _ authlib.ListRequest) (authlib.ItemChecker, authlib.Zookie, error) {
	return func(string, string) bool { return false }, authlib.NoopZookie{}, nil
}

// RebuildIndexes implements resourcepb.ResourceIndexClient.
func (m *mockSearchClient) RebuildIndexes(ctx context.Context, in *resourcepb.RebuildIndexesRequest, opts ...grpc.CallOption) (*resourcepb.RebuildIndexesResponse, error) {
	return nil, fmt.Errorf("not implemented")
}

// VectorSearch implements resourcepb.ResourceIndexClient.
func (m *mockSearchClient) VectorSearch(ctx context.Context, in *resourcepb.VectorSearchRequest, opts ...grpc.CallOption) (*resourcepb.VectorSearchResponse, error) {
	return nil, fmt.Errorf("not implemented")
}

// HybridSearch implements resourcepb.ResourceIndexClient.
func (m *mockSearchClient) HybridSearch(ctx context.Context, in *resourcepb.HybridSearchRequest, opts ...grpc.CallOption) (*resourcepb.HybridSearchResponse, error) {
	return nil, fmt.Errorf("not implemented")
}

func TestValidateOnDeleteUsesTheFinalizerDecision(t *testing.T) {
	zero := int64(0)
	notEmpty := &mockSearchClient{stats: &resourcepb.ResourceStatsResponse{Stats: []*resourcepb.ResourceStatsResponse_Stats{
		{Group: "dashboard.grafana.app", Resource: "dashboards", Count: 1},
	}}}
	folder := func(finalizers ...string) *folders.Folder {
		return &folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "f", Finalizers: finalizers}}
	}
	force := &metav1.DeleteOptions{GracePeriodSeconds: &zero}
	cascade := folders.CascadeDeleteFinalizer

	// Delete admission sees the stored folder, while the delete persists the decision: a forced delete
	// bypasses the empty check only for a folder that ends up with the finalizer.
	require.NoError(t, validateOnDelete(withCascadeFinalizerOnDelete(t.Context(), true), folder(), notEmpty, nil, force, false, nil))
	require.ErrorContains(t, validateOnDelete(withCascadeFinalizerOnDelete(t.Context(), false), folder(cascade), notEmpty, nil, force, false, nil), "folder.not-empty")
	require.NoError(t, validateOnDelete(t.Context(), folder(cascade), notEmpty, nil, force, false, nil), "without a decision the stored folder decides")
}

func newClaimClient(claims ...runtime.Object) (resourceClientFunc, *dynamicfake.FakeDynamicClient) {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{externalResourceClaimGVR: "ExternalResourceClaimList"}, claims...)
	return func(context.Context) (*dynamic.NamespaceableResourceInterface, error) {
		c := dyn.Resource(externalResourceClaimGVR)
		return &c, nil
	}, dyn
}

func unstructuredClaim(name, folderUID string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(externalResourceClaimGVR.GroupVersion().WithKind("ExternalResourceClaim"))
	u.SetNamespace("default")
	u.SetName(name)
	u.SetLabels(map[string]string{externalResourceFolderLabel: folderUID})
	return u
}

func TestValidateOnDeletePendingExternalResources(t *testing.T) {
	zero := int64(0)
	force := &metav1.DeleteOptions{GracePeriodSeconds: &zero}
	parent := &folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "parent", Namespace: "default"}}
	child := folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "child", Namespace: "default", Annotations: map[string]string{utils.AnnoKeyFolder: "parent"}}}
	grandchild := folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "grandchild", Namespace: "default", Annotations: map[string]string{utils.AnnoKeyFolder: "child"}}}
	searcher := func() *mockSearchClient {
		return &mockSearchClient{
			stats:   &resourcepb.ResourceStatsResponse{Stats: []*resourcepb.ResourceStatsResponse_Stats{}},
			folders: []folders.Folder{child, grandchild},
		}
	}

	for _, tc := range []struct {
		name  string
		claim *unstructured.Unstructured
	}{
		{"claim in the folder", unstructuredClaim("synthetic-monitoring-1", "parent")},
		{"claim in a nested folder", unstructuredClaim("synthetic-monitoring-2", "grandchild")},
	} {
		t.Run("blocked with a "+tc.name, func(t *testing.T) {
			claims, _ := newClaimClient(tc.claim, unstructuredClaim("synthetic-monitoring-9", "elsewhere"))
			// Forced, so the blocker must run before the force bypass.
			err := validateOnDelete(t.Context(), parent, searcher(), claims, force, true, nil)
			require.ErrorIs(t, err, errFolderHasPendingExternalResources)
			var apiStatus apierrors.APIStatus
			require.ErrorAs(t, err, &apiStatus)
			require.Equal(t, int32(http.StatusConflict), apiStatus.Status().Code)
			require.Contains(t, apiStatus.Status().Message, "folder has pending external resources")
		})
	}

	t.Run("folder UIDs that aren't label values don't fail the check", func(t *testing.T) {
		root := &folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "_ops", Namespace: "default"}}
		s := &mockSearchClient{folders: []folders.Folder{
			{ObjectMeta: metav1.ObjectMeta{Name: "team-", Namespace: "default", Annotations: map[string]string{utils.AnnoKeyFolder: "_ops"}}},
			{ObjectMeta: metav1.ObjectMeta{Name: "deep", Namespace: "default", Annotations: map[string]string{utils.AnnoKeyFolder: "team-"}}},
		}}
		claims, _ := newClaimClient(unstructuredClaim("synthetic-monitoring-4", "deep"))
		require.ErrorIs(t, validateOnDelete(t.Context(), root, s, claims, force, true, nil), errFolderHasPendingExternalResources)
	})

	t.Run("allowed with no claims in the subtree", func(t *testing.T) {
		claims, _ := newClaimClient(unstructuredClaim("synthetic-monitoring-9", "elsewhere"))
		require.NoError(t, validateOnDelete(t.Context(), parent, searcher(), claims, nil, false, nil))
	})

	t.Run("allowed when the external resource group is missing", func(t *testing.T) {
		s := searcher()
		claims, dyn := newClaimClient()
		dyn.PrependReactor("list", externalResourceClaimGVR.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewNotFound(externalResourceClaimGVR.GroupResource(), "")
		})
		require.NoError(t, validateOnDelete(t.Context(), parent, s, claims, force, true, nil))
		require.Zero(t, s.searchCalls, "descendants are not walked when the group is missing")
	})
}

// capSearcher fails every search after maxCalls, so a walk that never terminates fails the test
// instead of hanging it.
type capSearcher struct {
	*mockSearchClient
	maxCalls int
}

func (c *capSearcher) Search(ctx context.Context, req *resourcepb.ResourceSearchRequest, opts ...grpc.CallOption) (*resourcepb.ResourceSearchResponse, error) {
	if c.searchCalls >= c.maxCalls {
		return nil, errors.New("too many searches: the descendant walk did not terminate")
	}
	return c.mockSearchClient.Search(ctx, req, opts...)
}

func TestValidateOnDeleteExternalResourceDescendantWalk(t *testing.T) {
	zero := int64(0)
	force := &metav1.DeleteOptions{GracePeriodSeconds: &zero}
	in := func(name, parent string) folders.Folder {
		return folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", Annotations: map[string]string{utils.AnnoKeyFolder: parent}}}
	}
	root := &folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: "default"}}

	t.Run("a stale index that shows a folder under its own descendant does not loop", func(t *testing.T) {
		// b is a child of a, and a is a child of b: the shape a stale index shows after two moves.
		s := &capSearcher{mockSearchClient: &mockSearchClient{folders: []folders.Folder{in("b", "a"), in("a", "b")}}, maxCalls: 20}
		claims, _ := newClaimClient(unstructuredClaim("c", "elsewhere"))
		require.NoError(t, validateOnDelete(t.Context(), root, s, claims, force, true, nil))
		require.Less(t, s.searchCalls, 20)
	})

	t.Run("a tree deeper than the folder nesting limit is refused rather than walked without end", func(t *testing.T) {
		chain := make([]folders.Folder, 0, 30)
		parent := "a"
		for i := range 30 {
			name := fmt.Sprintf("n%d", i)
			chain = append(chain, in(name, parent))
			parent = name
		}
		s := &capSearcher{mockSearchClient: &mockSearchClient{folders: chain}, maxCalls: 20}
		claims, _ := newClaimClient(unstructuredClaim("c", "elsewhere"))
		err := validateOnDelete(t.Context(), root, s, claims, force, true, nil)
		require.Error(t, err)
		require.NotErrorIs(t, err, errFolderHasPendingExternalResources)
		require.Less(t, s.searchCalls, 20)
	})

	t.Run("claims below the first page of child folders are found", func(t *testing.T) {
		old := childFolderPageSize
		childFolderPageSize = 2
		t.Cleanup(func() { childFolderPageSize = old })
		kids := make([]folders.Folder, 0, 5)
		for i := range 5 {
			kids = append(kids, in(fmt.Sprintf("k%d", i), "a"))
		}
		s := &mockSearchClient{folders: kids, paginate: true}
		claims, _ := newClaimClient(unstructuredClaim("c", "k4"))
		require.ErrorIs(t, validateOnDelete(t.Context(), root, s, claims, force, true, nil), errFolderHasPendingExternalResources)
		require.Greater(t, s.searchCalls, 2, "the walk read more than one page")
	})

	t.Run("a claim lookup that fails for another reason refuses the delete", func(t *testing.T) {
		for _, lookupErr := range []error{
			apierrors.NewForbidden(externalResourceClaimGVR.GroupResource(), "", errors.New("denied")),
			apierrors.NewInternalError(errors.New("plugin unavailable")),
		} {
			claims, dyn := newClaimClient()
			dyn.PrependReactor("list", externalResourceClaimGVR.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, lookupErr
			})
			err := validateOnDelete(t.Context(), root, &mockSearchClient{}, claims, force, true, nil)
			require.Error(t, err)
			require.NotErrorIs(t, err, errFolderHasPendingExternalResources)
		}
	})
}

func TestValidateOnDeleteForceBypassWithLinks(t *testing.T) {
	zero := int64(0)
	force := &metav1.DeleteOptions{GracePeriodSeconds: &zero}
	in := func(name, parent string) folders.Folder {
		return folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", Annotations: map[string]string{utils.AnnoKeyFolder: parent}}}
	}
	root := func() *folders.Folder {
		return &folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "default", Finalizers: []string{folders.CascadeDeleteFinalizer}}}
	}
	// A link in the grandchild of the root only: counts answer for the folders they are asked about.
	withLinks := func() *mockSearchClient {
		return &mockSearchClient{
			folders: []folders.Folder{in("child", "root"), in("grandchild", "child")},
			stats:   &resourcepb.ResourceStatsResponse{Stats: []*resourcepb.ResourceStatsResponse_Stats{{Group: "externalresource.ext.grafana.app", Resource: "externalresources", Count: 2}}},
			statsFunc: func(r *resourcepb.ResourceStatsRequest) *resourcepb.ResourceStatsResponse {
				if slices.Contains(r.Folder, "grandchild") {
					return &resourcepb.ResourceStatsResponse{Stats: []*resourcepb.ResourceStatsResponse_Stats{{Group: "externalresource.ext.grafana.app", Resource: "externalresources", Count: 2}}}
				}
				return &resourcepb.ResourceStatsResponse{}
			},
		}
	}

	t.Run("the controller's force bypass is refused while the subtree holds links", func(t *testing.T) {
		s := withLinks()
		err := validateOnDelete(t.Context(), root(), s, nil, force, false, nil)
		require.ErrorContains(t, err, "folder.not-empty")
		require.ErrorContains(t, err, "externalresources")

		require.NotEmpty(t, s.statsRequests)
		for _, r := range s.statsRequests {
			require.Contains(t, r.Kinds, "externalresource.ext.grafana.app/externalresources")
		}
	})

	t.Run("the controller's force bypass still works without links", func(t *testing.T) {
		s := withLinks()
		s.statsFunc = nil
		s.stats = &resourcepb.ResourceStatsResponse{}
		require.NoError(t, validateOnDelete(t.Context(), root(), s, nil, force, false, nil))
	})

	t.Run("a failed link count refuses the bypass", func(t *testing.T) {
		s := withLinks()
		s.statsFunc = nil
		s.statsErr = errors.New("boom")
		require.Error(t, validateOnDelete(t.Context(), root(), s, nil, force, false, nil))
	})

	t.Run("the synchronous cascade removes the links itself, so its force bypass is kept", func(t *testing.T) {
		plain := &folders.Folder{ObjectMeta: metav1.ObjectMeta{Name: "root", Namespace: "default"}}
		require.NoError(t, validateOnDelete(t.Context(), plain, withLinks(), nil, force, true, nil))
	})
}
