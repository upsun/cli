package mockapi

import (
	"slices"
	"sync"
)

type store struct {
	sync.RWMutex
	accessStore
	teamStore
	myUser          *User
	orgs            map[string]*Org
	projects        map[string]*Project
	environments    map[string]*Environment
	subscriptions   map[string]*Subscription
	billingProfiles map[string]*BillingProfile
	regions         []*Region
	projectAddons   map[string][]*ProjectAddon
	userGrants      []*UserGrant

	canCreate map[string]*CanCreateResponse

	activities        map[string]map[string]*Activity
	activityResult    string
	projectBackups    map[string]map[string]*Backup
	projectVariables  map[string][]*Variable
	envLevelVariables map[string]map[string][]*EnvLevelVariable

	projectDomains      map[string][]*Domain
	projectIntegrations map[string][]*Integration
	projectCertificates map[string][]*Certificate

	environmentDomains     map[string][]*Domain
	backupRestores         map[string][]map[string]any
	projectSettingsPatches map[string][]map[string]any
	autoscalingPatches     map[string][]map[string]any

	sshKeySource     string
	sshKeys          []*SSHKey
	otherUserSSHKeys []string
}

func (s *store) SetEnvironments(envs []*Environment) {
	s.Lock()
	defer s.Unlock()
	s.environments = make(map[string]*Environment, len(envs))
	for _, e := range envs {
		s.environments[e.ID] = e
	}
}

func (s *store) findEnvironment(projectID, envID string) *Environment {
	s.RLock()
	defer s.RUnlock()
	for id, e := range s.environments {
		if e.Project == projectID && id == envID {
			return e
		}
	}
	return nil
}

func (s *store) SetProjects(pros []*Project) {
	s.Lock()
	defer s.Unlock()
	s.projects = make(map[string]*Project, len(pros))
	for _, p := range pros {
		s.projects[p.ID] = p
	}
}

func (s *store) SetOrgs(orgs []*Org) {
	s.Lock()
	defer s.Unlock()
	s.orgs = make(map[string]*Org, len(orgs))
	for _, o := range orgs {
		s.orgs[o.ID] = o
	}
}

// SetRegions sets the regions. By default, there is one, "test-region".
func (s *store) SetRegions(regions []*Region) {
	s.Lock()
	defer s.Unlock()
	s.regions = regions
}

func (s *store) SetCanCreate(orgID string, r *CanCreateResponse) {
	s.Lock()
	defer s.Unlock()
	if s.canCreate == nil {
		s.canCreate = make(map[string]*CanCreateResponse)
	}
	s.canCreate[orgID] = r
}

func (s *store) SetUserGrants(grants []*UserGrant) {
	s.Lock()
	defer s.Unlock()
	s.userGrants = grants
}

func (s *store) SetMyUser(u *User) {
	s.myUser = u
}

func (s *store) SetProjectActivities(projectID string, activities []*Activity) {
	s.Lock()
	defer s.Unlock()
	if s.activities == nil {
		s.activities = make(map[string]map[string]*Activity)
	}
	if s.activities[projectID] == nil {
		s.activities[projectID] = make(map[string]*Activity)
	}
	for _, a := range activities {
		s.activities[projectID][a.ID] = a
	}
}

func (s *store) SetProjectBackups(projectID string, backups []*Backup) {
	s.Lock()
	defer s.Unlock()
	if s.projectBackups == nil {
		s.projectBackups = make(map[string]map[string]*Backup)
	}
	if s.projectBackups[projectID] == nil {
		s.projectBackups[projectID] = make(map[string]*Backup)
	}
	for _, b := range backups {
		s.projectBackups[projectID][b.ID] = b
	}
}

func (s *store) addProjectBackup(projectID string, backup *Backup) {
	s.Lock()
	defer s.Unlock()
	if s.projectBackups == nil {
		s.projectBackups = make(map[string]map[string]*Backup)
	}
	if s.projectBackups[projectID] == nil {
		s.projectBackups[projectID] = make(map[string]*Backup)
	}
	s.projectBackups[projectID][backup.ID] = backup
}

func (s *store) SetProjectVariables(projectID string, vars []*Variable) {
	s.Lock()
	defer s.Unlock()
	if s.projectVariables == nil {
		s.projectVariables = make(map[string][]*Variable)
	}
	s.projectVariables[projectID] = vars
}

func (s *store) SetEnvLevelVariables(projectID, environmentID string, vars []*EnvLevelVariable) {
	s.Lock()
	defer s.Unlock()
	if s.envLevelVariables == nil {
		s.envLevelVariables = make(map[string]map[string][]*EnvLevelVariable)
	}
	if s.envLevelVariables[projectID] == nil {
		s.envLevelVariables[projectID] = make(map[string][]*EnvLevelVariable)
	}
	for _, v := range vars {
		v.Project = projectID
		v.Environment = environmentID
	}
	s.envLevelVariables[projectID][environmentID] = vars
}

func (s *store) SetProjectDomains(projectID string, domains []*Domain) {
	s.Lock()
	defer s.Unlock()
	if s.projectDomains == nil {
		s.projectDomains = make(map[string][]*Domain)
	}
	s.projectDomains[projectID] = slices.Clone(domains)
}

func (s *store) SetProjectIntegrations(projectID string, integrations []*Integration) {
	s.Lock()
	defer s.Unlock()
	if s.projectIntegrations == nil {
		s.projectIntegrations = make(map[string][]*Integration)
	}
	s.projectIntegrations[projectID] = slices.Clone(integrations)
}

func (s *store) SetProjectCertificates(projectID string, certs []*Certificate) {
	s.Lock()
	defer s.Unlock()
	if s.projectCertificates == nil {
		s.projectCertificates = make(map[string][]*Certificate)
	}
	s.projectCertificates[projectID] = slices.Clone(certs)
}

func (s *store) SetBillingProfiles(profiles []*BillingProfile) {
	s.Lock()
	defer s.Unlock()
	s.billingProfiles = make(map[string]*BillingProfile, len(profiles))
	for _, p := range profiles {
		s.billingProfiles[p.ID] = p
	}
}

// BillingProfile returns a copy of a billing profile, e.g. to check updates.
func (s *store) BillingProfile(id string) *BillingProfile {
	s.RLock()
	defer s.RUnlock()
	p, ok := s.billingProfiles[id]
	if !ok {
		return nil
	}
	c := *p
	return &c
}
