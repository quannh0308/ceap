package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/app/install"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var ErrRuntimeNotSupported = errors.New("this stage cannot deploy app code")

const DefaultInstaller = "ceap"

type AppDeployer interface {
	CreateAppStack(ctx context.Context, req app.StackRequest) error
	DeleteAppStack(ctx context.Context, name string) error
	WriteAppSecret(ctx context.Context, name string, value []byte) error
	DeleteAppSecret(ctx context.Context, name string) error
}

type InstallStarter interface {
	StartInstall(ctx context.Context, ev install.Event) error
}

type AppRegistry interface {
	RecordAppVersion(ctx context.Context, v store.AppVersion) (int, error)
	PutInstall(ctx context.Context, in store.Install) error
	DeleteInstall(ctx context.Context, appID string) error
	ListInstalls(ctx context.Context) ([]store.Install, error)
	SetInstallConfig(ctx context.Context, appID string, values map[string]string, secretsSet []string) error
	DisableInstall(ctx context.Context, in store.Install) error
}

func (s *Server) ListApps(ctx context.Context, _ gen.ListAppsRequestObject) (gen.ListAppsResponseObject, error) {
	installs, disabled, err := s.readAppStates(ctx)
	if err != nil {
		return nil, err
	}
	entries := s.deps.Apps.Apps()
	items := make([]gen.AppSummary, 0, len(entries))
	for i := range entries {
		items = append(items, convertAppSummary(&entries[i].Manifest, installs, disabled))
	}
	return gen.ListApps200JSONResponse{Items: items}, nil
}

func (s *Server) GetApp(ctx context.Context, req gen.GetAppRequestObject) (gen.GetAppResponseObject, error) {
	entry, err := s.deps.Apps.FindApp(req.Id)
	if err != nil {
		return nil, err
	}
	installs, disabled, err := s.readAppStates(ctx)
	if err != nil {
		return nil, err
	}
	m := &entry.Manifest
	sum := convertAppSummary(m, installs, disabled)
	detail := gen.AppDetail{
		Id: sum.Id, Version: sum.Version, Publisher: sum.Publisher, Summary: sum.Summary, Runtime: gen.AppDetailRuntime(sum.Runtime),
		Provides: sum.Provides, Installed: sum.Installed, ManifestYaml: string(entry.Raw),
		InstalledByDefault: sum.InstalledByDefault, Disabled: sum.Disabled, CostPerRun: sum.CostPerRun,
	}
	detail.Config = make([]gen.AppConfigKey, 0, len(m.Config))
	for _, k := range m.Config {
		detail.Config = append(detail.Config, gen.AppConfigKey{Key: k.Key, Secret: k.Secret})
	}
	detail.Permissions = make([]gen.AppPermission, 0, len(m.Permissions))
	for _, p := range m.Permissions {
		perm := gen.AppPermission{Network: &p.Network}
		if p.Secrets != "" {
			perm.Secrets = (*gen.AppPermissionSecrets)(&p.Secrets)
		}
		if len(p.Bedrock) > 0 {
			perm.Bedrock = &p.Bedrock
		}
		if p.Vectors != "" {
			perm.Vectors = (*gen.AppPermissionVectors)(&p.Vectors)
		}
		detail.Permissions = append(detail.Permissions, perm)
	}
	return gen.GetApp200JSONResponse(detail), nil
}

func (s *Server) InstallApp(ctx context.Context, req gen.InstallAppRequestObject) (gen.InstallAppResponseObject, error) {
	entry, err := s.deps.Apps.FindApp(req.Id)
	if err != nil {
		return nil, err
	}
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkNotInstalled(ctx, req.Id); err != nil {
		return nil, err
	}
	if entry.Manifest.Runtime() == app.RuntimeLambda && s.deps.Installer != nil {
		return s.startInstall(ctx, &entry, person)
	}
	now := s.deps.Now().UTC()
	in := store.Install{AppID: req.Id, Version: entry.Manifest.Version, InstalledBy: person, InstalledAt: now, Runtime: entry.Manifest.Runtime()}
	key, err := s.deployAppRuntime(ctx, &entry.Manifest, &in)
	if err != nil {
		return nil, err
	}
	in.Registry, err = s.deps.AppRegistry.RecordAppVersion(ctx, store.AppVersion{
		AppID: req.Id, Version: entry.Manifest.Version, Hash: store.HashManifest(entry.Raw), ManifestYAML: string(entry.Raw), RecordedAt: now,
	})
	if err != nil {
		return nil, err
	}
	if err := s.deps.AppRegistry.PutInstall(ctx, in); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, person, "install", "app:"+req.Id); err != nil {
		return nil, err
	}
	out := convertInstall(&in)
	if in.Runtime == app.RuntimeExternal {
		out.SigningKey = &key
	}
	return gen.InstallApp200JSONResponse(out), nil
}

func (s *Server) checkNotInstalled(ctx context.Context, appID string) error {
	installs, err := s.readInstalls(ctx)
	if err != nil {
		return err
	}
	if in, ok := installs[appID]; ok && in.Status != install.StatusFailed {
		return fmt.Errorf("install %s: %w", appID, store.ErrAppInstalled)
	}
	return nil
}

func (s *Server) startInstall(ctx context.Context, entry *app.Entry, person string) (gen.InstallAppResponseObject, error) {
	m := &entry.Manifest
	ev := install.Event{AppID: m.App, Version: m.Version, Manifest: string(entry.Raw), Hash: store.HashManifest(entry.Raw), InstalledBy: person}
	if err := s.deps.Installer.StartInstall(ctx, ev); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, person, "install", "app:"+m.App); err != nil {
		return nil, err
	}
	in := store.Install{AppID: m.App, Version: m.Version, InstalledBy: person, InstalledAt: s.deps.Now().UTC(), Runtime: app.RuntimeLambda, Status: install.StatusInstalling}
	return gen.InstallApp202JSONResponse(convertInstall(&in)), nil
}

func (s *Server) deployAppRuntime(ctx context.Context, m *app.Manifest, in *store.Install) (string, error) {
	if in.Runtime == app.RuntimeDeclarative || in.Runtime == app.RuntimeGlue {
		return "", nil
	}
	if s.deps.AppDeployer == nil {
		return "", fmt.Errorf("install %s: %w", in.AppID, ErrRuntimeNotSupported)
	}
	key := s.deps.NewSigningKey()
	if err := s.deps.AppDeployer.WriteAppSecret(ctx, app.SigningKeyName(s.cfg.Stage, in.AppID), []byte(key)); err != nil {
		return "", err
	}
	if in.Runtime == app.RuntimeExternal {
		in.Target = m.Endpoint()
		return key, nil
	}
	in.StackName, in.StackStatus = app.StackName(s.cfg.Stage, in.AppID), app.StackCreating
	base := s.cfg.AppCodePrefix + in.AppID + "/"
	return key, s.deps.AppDeployer.CreateAppStack(ctx, app.StackRequest{
		Name:        in.StackName,
		TemplateURL: fmt.Sprintf("https://%s.s3.%s.amazonaws.com/%s%s", s.cfg.ArtifactsBucket, s.cfg.Region, base, app.TemplateFile),
		RoleARN:     s.cfg.AppDeployerRole,
		Parameters:  map[string]string{"CodeBucket": s.cfg.ArtifactsBucket, "CodeKey": base + app.HandlerFile},
	})
}

func (s *Server) UninstallApp(ctx context.Context, req gen.UninstallAppRequestObject) (gen.UninstallAppResponseObject, error) {
	entry, err := s.deps.Apps.FindApp(req.Id)
	if err != nil {
		return nil, err
	}
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	in, ok, err := s.readInstall(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("uninstall %s: %w", req.Id, store.ErrAppNotInstalled)
	}
	if err := s.purgeAppData(ctx, &entry.Manifest, in); err != nil {
		return nil, err
	}
	if err := s.removeAppEverywhere(ctx, person, in); err != nil {
		return nil, err
	}
	if err := s.removeInstall(ctx, in, entry.Manifest.Default); err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, person, "uninstall", "app:"+req.Id); err != nil {
		return nil, err
	}
	return gen.UninstallApp204Response{}, nil
}

func (s *Server) purgeAppData(ctx context.Context, m *app.Manifest, in store.Install) error {
	run := s.deps.Connectors.Run
	if !m.UsesVectors() || in.StackName == "" || run.Invoker == nil || run.Keys == nil {
		return nil
	}
	key, err := run.Keys.GetSecret(ctx, app.SigningKeyName(s.cfg.Stage, in.AppID))
	if err != nil {
		return fmt.Errorf("purge %s: %w", in.AppID, err)
	}
	d := app.Dispatcher{Invoker: run.Invoker, Target: app.Target{Runtime: app.TargetLambda, Name: in.StackName}, Key: key, Sleep: dataset.SleepContext}
	req := app.ChannelRequest{ActionID: "purge-" + in.AppID, IdempotencyKey: "purge:" + s.deps.Now().UTC().Format(time.RFC3339), Kind: "purge", Gap: map[string]any{}, Config: map[string]string{}}
	reply, err := app.DispatchAction(ctx, d, req)
	if err == nil && reply.Status != app.StatusSent {
		err = fmt.Errorf("the app replied %s: %w", reply.Status, app.ErrBadReply)
	}
	if err != nil {
		return fmt.Errorf("purge the indexes of %s before uninstall: %w", in.AppID, err)
	}
	return nil
}

func (s *Server) removeAppEverywhere(ctx context.Context, person string, in store.Install) error {
	if err := s.disableAppEverywhere(ctx, person, in.AppID); err != nil {
		return err
	}
	if err := s.removeAppConnectors(ctx, in.AppID); err != nil {
		return err
	}
	if err := s.removeConfigSecrets(ctx, in); err != nil {
		return err
	}
	return s.removeAppRuntime(ctx, in)
}

func (s *Server) removeAppRuntime(ctx context.Context, in store.Install) error {
	if in.Runtime == "" || in.Runtime == app.RuntimeDeclarative || in.Runtime == app.RuntimeGlue || s.deps.AppDeployer == nil {
		return nil
	}
	if in.StackName != "" {
		if err := s.deps.AppDeployer.DeleteAppStack(ctx, in.StackName); err != nil {
			return err
		}
	}
	return s.deps.AppDeployer.DeleteAppSecret(ctx, app.SigningKeyName(s.cfg.Stage, in.AppID))
}

func (s *Server) removeInstall(ctx context.Context, in store.Install, byDefault bool) error {
	if !byDefault {
		return s.deps.AppRegistry.DeleteInstall(ctx, in.AppID)
	}
	in.ByDefault, in.Config, in.SecretsSet = false, nil, nil
	return s.deps.AppRegistry.DisableInstall(ctx, in)
}

func (s *Server) readInstalls(ctx context.Context) (map[string]store.Install, error) {
	installs, _, err := s.readAppStates(ctx)
	return installs, err
}

func (s *Server) readAppStates(ctx context.Context) (installs map[string]store.Install, disabled map[string]bool, err error) {
	list, err := s.deps.AppRegistry.ListInstalls(ctx)
	if err != nil {
		return nil, nil, err
	}
	installs = make(map[string]store.Install, len(list))
	disabled = map[string]bool{}
	for i := range list {
		if list[i].Disabled {
			disabled[list[i].AppID] = true
			continue
		}
		installs[list[i].AppID] = list[i]
	}
	s.addDefaultInstalls(installs, disabled)
	return installs, disabled, nil
}

func (s *Server) addDefaultInstalls(installs map[string]store.Install, disabled map[string]bool) {
	entries := s.deps.Apps.Apps()
	for i := range entries {
		m := &entries[i].Manifest
		if _, ok := installs[m.App]; ok || !m.Default || disabled[m.App] {
			continue
		}
		installs[m.App] = store.Install{AppID: m.App, Version: m.Version, InstalledBy: DefaultInstaller, InstalledAt: s.deps.Now().UTC(), Runtime: m.Runtime(), ByDefault: true}
	}
}

func convertAppSummary(m *app.Manifest, installs map[string]store.Install, disabled map[string]bool) gen.AppSummary {
	p := gen.AppProvides{
		Templates: m.TemplateNames(), Channels: joinChannels(m.Provides.Channels), Methods: joinChannels(m.Provides.Methods),
		Connectors: []string{}, Models: []string{}, Panels: []string{},
	}
	for _, c := range m.Provides.Connectors {
		p.Connectors = append(p.Connectors, c.Name)
	}
	for _, n := range m.Provides.Models {
		p.Models = append(p.Models, n.Name)
	}
	for _, n := range m.Provides.Panels {
		p.Panels = append(p.Panels, n.Name)
	}
	if len(m.Provides.Stages) > 0 {
		stages := make([]string, 0, len(m.Provides.Stages))
		for _, st := range m.Provides.Stages {
			stages = append(stages, strings.TrimSuffix(st.Stage+"/"+strings.Join(st.Outcomes, ",")+"/"+st.Output, "/"))
		}
		p.Stages = &stages
	}
	out := gen.AppSummary{
		Id: m.App, Version: m.Version, Publisher: m.Publisher, Summary: m.Summary,
		Runtime: gen.AppSummaryRuntime(m.Runtime()), Provides: p,
	}
	if m.Default {
		byDefault, off := true, disabled[m.App]
		out.InstalledByDefault, out.Disabled = &byDefault, &off
	}
	if m.CostPerRun != "" {
		out.CostPerRun = &m.CostPerRun
	}
	if in, ok := installs[m.App]; ok {
		installed := convertInstall(&in)
		out.Installed = &installed
	}
	return out
}

func optionalText(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func optionalCount(v int64) *int64 {
	if v == 0 {
		return nil
	}
	return &v
}

func joinChannels(channels []app.Channel) []string {
	out := make([]string, 0, len(channels))
	for _, c := range channels {
		out = append(out, c.Kind+"/"+c.Name)
	}
	return out
}

func convertInstall(in *store.Install) gen.AppInstall {
	out := gen.AppInstall{
		AppId: in.AppID, Version: in.Version, RegistryVersion: in.Registry, InstalledBy: in.InstalledBy, InstalledAt: in.InstalledAt,
	}
	if in.Runtime != "" {
		out.Runtime = (*gen.AppInstallRuntime)(&in.Runtime)
	}
	if in.StackName != "" {
		out.StackName, out.StackStatus = &in.StackName, &in.StackStatus
	}
	if in.Status != "" {
		out.Status = (*gen.AppInstallStatus)(&in.Status)
		out.FailedStep, out.Reason = optionalText(in.FailedStep), optionalText(in.Reason)
	}
	if len(in.Config) > 0 {
		values := maps.Clone(in.Config)
		out.Config = &values
	}
	if len(in.SecretsSet) > 0 {
		set := slices.Clone(in.SecretsSet)
		out.SecretsSet = &set
	}
	return out
}

func mapAppError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, app.ErrUnknownApp), errors.Is(err, store.ErrAppNotInstalled):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, store.ErrAppInstalled):
		body.Code = "app_installed"
		return http.StatusConflict, body, true
	case errors.Is(err, ErrRuntimeNotSupported):
		body.Code = "runtime_not_supported"
		return http.StatusBadRequest, body, true
	case errors.Is(err, ErrChecksNotConfigured):
		body.Code = "checks_not_configured"
		return http.StatusConflict, body, true
	case errors.Is(err, app.ErrInstallFailed):
		body.Code = "install_failed"
		return http.StatusBadGateway, body, true
	case errors.Is(err, app.ErrConnectorNotEnabled):
		body.Code = "connector_not_enabled"
		return http.StatusNotFound, body, true
	case errors.Is(err, app.ErrConnectorBusy):
		body.Code = "connector_busy"
		return http.StatusConflict, body, true
	case errors.Is(err, app.ErrRunNotFound):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, app.ErrNoQueue):
		body.Code = "runtime_not_supported"
		return http.StatusBadRequest, body, true
	}
	return 0, body, false
}

type installedApps struct {
	catalog  app.Catalog
	registry AppRegistry
	enables  AppEnableStore
	programs program.Store
	pending  *[]string
}

func (s *Server) buildInstalledApps(ctx context.Context) (apps program.InstalledApps, pending *[]string) {
	if s.deps.AppRegistry == nil || s.deps.AppEnables == nil {
		return nil, nil
	}
	a := installedApps{catalog: s.deps.Apps, registry: s.deps.AppRegistry, enables: s.deps.AppEnables, pending: &[]string{}}
	if s.deps.IsAppApprover != nil && s.deps.IsAppApprover(ctx) {
		a.programs = s.deps.Programs
	}
	return a, a.pending
}

func (a installedApps) CheckAppChannel(ctx context.Context, programID, appID, kind, name string) (string, error) {
	entry, err := a.catalog.FindApp(appID)
	if errors.Is(err, app.ErrUnknownApp) {
		return "app " + appID + " is not in the catalog", nil
	}
	if err != nil {
		return "", err
	}
	list, err := a.registry.ListInstalls(ctx)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(list, func(in store.Install) bool {
		return in.AppID == appID && !in.Disabled && (in.Status == "" || in.Status == install.StatusInstalled)
	}) { //nolint:gocritic // the predicate signature is fixed
		return "app " + appID + " is not installed in this stage", nil
	}
	p := entry.Manifest.Provides
	if !slices.ContainsFunc(slices.Concat(p.Channels, p.Methods), func(c app.Channel) bool { return c.Kind == kind && c.Name == name }) {
		return fmt.Sprintf("app %s does not provide %s for %s", appID, name, kind), nil
	}
	return a.checkEnabled(ctx, programID, appID)
}

func (a installedApps) checkEnabled(ctx context.Context, programID, appID string) (string, error) {
	enabled, err := a.enables.ListProgramApps(ctx, programID)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(enabled, func(e store.AppEnable) bool { return e.AppID == appID }) {
		return "", nil
	}
	isNew, err := a.isNewProgram(ctx, programID)
	if err != nil || isNew {
		*a.pending = append(*a.pending, appID)
		return "", err
	}
	return "app " + appID + " is not enabled for program " + programID + "; enable it on the program page", nil
}

func (a installedApps) isNewProgram(ctx context.Context, programID string) (bool, error) {
	if a.programs == nil {
		return false, nil
	}
	_, err := a.programs.GetLatestProgram(ctx, programID)
	if !errors.Is(err, program.ErrProgramNotFound) {
		return false, err
	}
	return true, nil
}
