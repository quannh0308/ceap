package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	ApproverGroup     = "approvers"
	maxConfigValueLen = 4096
)

var (
	ErrNotAppApprover       = errors.New("only members of the approvers group may change apps")
	ErrAppNotInstalled      = errors.New("app is not installed in this stage")
	ErrAppNotEnabled        = errors.New("app is not enabled for the program")
	ErrTemplateNotInstalled = errors.New("the template's app is not installed in this stage")
)

type AppEnableStore interface {
	PutAppEnable(ctx context.Context, e store.AppEnable) error
	DeleteAppEnable(ctx context.Context, programID, appID string) (bool, error)
	ListProgramApps(ctx context.Context, programID string) ([]store.AppEnable, error)
	ListAppPrograms(ctx context.Context, appID string) ([]store.AppEnable, error)
}

type AuditLog interface {
	WriteAuditEntry(ctx context.Context, e store.AuditEntry) error
}

func (s *Server) checkAppApprover(ctx context.Context) (string, error) {
	person := s.deps.Person(ctx)
	if person == "" {
		return "", dataset.ErrNoActor
	}
	if !org.Decided(ctx) && !s.deps.IsAppApprover(ctx) {
		return "", ErrNotAppApprover
	}
	return person, nil
}

func (s *Server) writeAudit(ctx context.Context, actor, action, target string) error {
	return s.deps.Audit.WriteAuditEntry(ctx, store.AuditEntry{ID: s.deps.NewID(), Actor: actor, Action: action, Target: target, At: s.deps.Now().UTC()})
}

func (s *Server) EnableProgramApp(ctx context.Context, req gen.EnableProgramAppRequestObject) (gen.EnableProgramAppResponseObject, error) {
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.deps.Apps.FindApp(req.AppId); err != nil {
		return nil, err
	}
	if _, err := s.deps.Programs.GetLatestProgram(ctx, req.Id); err != nil {
		return nil, err
	}
	installs, err := s.readInstalls(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := installs[req.AppId]; !ok {
		return nil, fmt.Errorf("enable %s: %w", req.AppId, ErrAppNotInstalled)
	}
	e := store.AppEnable{ProgramID: req.Id, AppID: req.AppId, EnabledBy: person, EnabledAt: s.deps.Now().UTC()}
	if err := s.deps.AppEnables.PutAppEnable(ctx, e); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, person, "enable", describeEnableTarget(req.Id, req.AppId)); err != nil {
		return nil, err
	}
	return gen.EnableProgramApp204Response{}, nil
}

func (s *Server) DisableProgramApp(ctx context.Context, req gen.DisableProgramAppRequestObject) (gen.DisableProgramAppResponseObject, error) {
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	found, err := s.deps.AppEnables.DeleteAppEnable(ctx, req.Id, req.AppId)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("disable %s for %s: %w", req.AppId, req.Id, ErrAppNotEnabled)
	}
	if err := s.writeAudit(ctx, person, "disable", describeEnableTarget(req.Id, req.AppId)); err != nil {
		return nil, err
	}
	return gen.DisableProgramApp204Response{}, nil
}

func (s *Server) ListProgramApps(ctx context.Context, req gen.ListProgramAppsRequestObject) (gen.ListProgramAppsResponseObject, error) {
	enables, err := s.deps.AppEnables.ListProgramApps(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	items := make([]gen.AppEnable, 0, len(enables))
	for _, e := range enables {
		items = append(items, gen.AppEnable{AppId: e.AppID, EnabledBy: e.EnabledBy, EnabledAt: e.EnabledAt.UTC()})
	}
	return gen.ListProgramApps200JSONResponse{Items: items}, nil
}

func describeEnableTarget(programID, appID string) string {
	return "program:" + programID + "/app:" + appID
}

func (s *Server) PutAppConfig(ctx context.Context, req gen.PutAppConfigRequestObject) (gen.PutAppConfigResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	entry, err := s.deps.Apps.FindApp(req.Id)
	if err != nil {
		return nil, err
	}
	values, secrets := readConfigBody(req.Body)
	if err := checkConfigKeys(&entry.Manifest, values, secrets); err != nil {
		return nil, err
	}
	in, ok, err := s.readInstall(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("configure %s: %w", req.Id, store.ErrAppNotInstalled)
	}
	set, err := s.writeConfigSecrets(ctx, req.Id, secrets, in.SecretsSet)
	if err != nil {
		return nil, err
	}
	if err := s.deps.AppRegistry.SetInstallConfig(ctx, req.Id, values, set); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, person, "configure", "app:"+req.Id); err != nil {
		return nil, err
	}
	return gen.PutAppConfig204Response{}, nil
}

func readConfigBody(body *gen.AppConfigRequest) (values, secrets map[string]string) {
	values, secrets = map[string]string{}, map[string]string{}
	if body.Values != nil {
		values = *body.Values
	}
	if body.Secrets != nil {
		secrets = *body.Secrets
	}
	return values, secrets
}

func checkConfigKeys(m *app.Manifest, values, secrets map[string]string) error {
	kinds := map[string]bool{}
	for _, k := range m.Config {
		kinds[k.Key] = k.Secret
	}
	for field, group := range map[string]map[string]string{"values": values, "secrets": secrets} {
		for key, v := range group {
			if err := checkConfigKey(kinds, field, key, v); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkConfigKey(kinds map[string]bool, field, key, value string) error {
	secret, known := kinds[key]
	switch {
	case !known:
		return &dataset.FieldError{Field: field + "." + key, Reason: "is not a config key of this app"}
	case secret != (field == "secrets"):
		return &dataset.FieldError{Field: field + "." + key, Reason: "belongs in " + map[bool]string{true: "secrets", false: "values"}[secret]}
	case strings.TrimSpace(value) == "" || len(value) > maxConfigValueLen:
		return &dataset.FieldError{Field: field + "." + key, Reason: fmt.Sprintf("must be 1 to %d characters", maxConfigValueLen)}
	}
	return nil
}

func (s *Server) writeConfigSecrets(ctx context.Context, appID string, secrets map[string]string, already []string) ([]string, error) {
	set := slices.Clone(already)
	if len(secrets) == 0 {
		return append([]string{}, set...), nil
	}
	if s.deps.AppDeployer == nil {
		return nil, fmt.Errorf("configure %s: %w", appID, ErrRuntimeNotSupported)
	}
	for key, value := range secrets {
		if err := s.deps.AppDeployer.WriteAppSecret(ctx, appkit.SecretName(s.cfg.Stage, appID, key), []byte(value)); err != nil {
			return nil, err
		}
		set = append(set, key)
	}
	slices.Sort(set)
	return slices.Compact(set), nil
}

func (s *Server) readInstall(ctx context.Context, appID string) (store.Install, bool, error) {
	installs, err := s.readInstalls(ctx)
	if err != nil {
		return store.Install{}, false, err
	}
	in, ok := installs[appID]
	return in, ok, nil
}

func (s *Server) disableAppEverywhere(ctx context.Context, person, appID string) error {
	enables, err := s.deps.AppEnables.ListAppPrograms(ctx, appID)
	if err != nil {
		return err
	}
	for _, e := range enables {
		if _, err := s.deps.AppEnables.DeleteAppEnable(ctx, e.ProgramID, appID); err != nil {
			return err
		}
		if err := s.writeAudit(ctx, person, "disable", describeEnableTarget(e.ProgramID, appID)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) removeAppConnectors(ctx context.Context, appID string) error {
	if s.deps.Connectors.Registry == nil || s.deps.Connectors.Schedules == nil {
		return nil
	}
	links, err := s.deps.Connectors.Registry.ListAppConnectors(ctx, appID)
	if err != nil {
		return err
	}
	for i := range links {
		if err := s.deps.Connectors.Schedules.DeleteConnectorSchedule(ctx, links[i].ScheduleName); err != nil {
			return err
		}
		if err := s.deps.Connectors.Registry.DeleteConnector(ctx, links[i].DatasetID, appID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) removeConfigSecrets(ctx context.Context, in store.Install) error {
	if s.deps.AppDeployer == nil {
		return nil
	}
	for _, key := range in.SecretsSet {
		if err := s.deps.AppDeployer.DeleteAppSecret(ctx, appkit.SecretName(s.cfg.Stage, in.AppID, key)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) checkTemplateInstalled(ctx context.Context, template string) error {
	appID, ok := s.deps.Apps.FindTemplateApp(template)
	if !ok {
		return nil
	}
	_, installed, err := s.readInstall(ctx, appID)
	if err != nil {
		return err
	}
	if !installed {
		return &TemplateNotInstalledError{Template: template, AppID: appID}
	}
	return nil
}

type TemplateNotInstalledError struct{ Template, AppID string }

func (e *TemplateNotInstalledError) Error() string {
	return "template " + e.Template + " belongs to app " + e.AppID + ", which is not installed; install it on the App Store page first"
}

func (e *TemplateNotInstalledError) Unwrap() error { return ErrTemplateNotInstalled }

func readApproverGroup(claims map[string]string) bool {
	raw := strings.Trim(claims["cognito:groups"], "[]")
	return slices.Contains(strings.FieldsFunc(raw, func(r rune) bool { return r == ' ' || r == ',' }), ApproverGroup)
}

func mapAdminError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, ErrNotAppApprover):
		body.Code, body.Message = "not_an_approver", "only members of the approvers group may install, configure, enable or uninstall apps"
		return http.StatusForbidden, body, true
	case errors.Is(err, ErrAppNotInstalled):
		body.Code, body.Message = "app_not_installed", "install the app in this stage before you enable it"
		return http.StatusBadRequest, body, true
	case errors.Is(err, ErrTemplateNotInstalled):
		body.Code, body.Message = "app_not_installed", err.Error()
		return http.StatusBadRequest, body, true
	case errors.Is(err, ErrAppNotEnabled):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	}
	return 0, body, false
}
