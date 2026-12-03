// Package routes provides the config for the available routes/endpoint for each service
// e.g. /api/users, /admin/users, etc.
package routes

import (
	"fmt"

	"miconsul/internal/jobs"
	mw "miconsul/internal/middleware"
	"miconsul/internal/server"
	"miconsul/internal/services/admin"
	"miconsul/internal/services/appointment"
	"miconsul/internal/services/asset"
	"miconsul/internal/services/auth"
	"miconsul/internal/services/clinic"
	"miconsul/internal/services/dashboard"
	"miconsul/internal/services/patient"
	"miconsul/internal/services/revenue"
	"miconsul/internal/services/theme"
	"miconsul/internal/services/user"
)

type routeBootstrap struct {
	name string
	fn   func(*server.Server, auth.Runtime) error
}

func RegisterServices(s *server.Server) error {
	s.Use(mw.LocaleLang())
	s.Use(mw.UITheme())

	authSvc, err := AuthRoutes(s)
	if err != nil {
		return fmt.Errorf("bootstrap auth routes: %w", err)
	}

	bootstraps := []routeBootstrap{
		{name: "user", fn: UserRoutes},
		{name: "admin", fn: AdminRoutes},
		{name: "dashboard", fn: DashboardRoutes},
		{name: "revenue", fn: RevenueRoutes},
		{name: "clinic", fn: ClinicsRoutes},
		{name: "patient", fn: PatientRoutes},
		{name: "appointment", fn: AppointmentRoutes},
		{name: "theme", fn: ThemeRoutes},
		{name: "asset", fn: AssetRoutes},
	}

	for _, rb := range bootstraps {
		if err := rb.fn(s, authSvc); err != nil {
			return fmt.Errorf("bootstrap %s routes: %w", rb.name, err)
		}
	}

	return nil
}

// AuthRoutes builds the auth service, registers its routes and returns it
// so the other route groups can use it in their auth middleware.
func AuthRoutes(s *server.Server) (auth.Runtime, error) {
	a, err := auth.New(s)
	if err != nil {
		return nil, err
	}

	a.Get("/signin", mw.MaybeAuthenticate(a), a.HandleSigninPage)
	a.All("/logout", a.HandleLogout)

	if a.LogtoEnabled() {
		a.Get("/signup", a.HandleProviderSignin)
		a.Get("/resetpassword", a.HandleProviderSignin)
	} else {
		a.Post("/signin", a.HandleSignin)
		a.Get("/signup", a.HandleSignupPage)
		a.Post("/signup", a.HandleSignup)
		a.Get("/signup/confirm/:token", a.HandleSignupConfirmEmail)
		a.Get("/resetpassword", a.HandleResetPasswordPage)
		a.Post("/resetpassword", a.HandleResetPassword)
		a.Get("/resetpassword/change/:token", a.HandleChangePasswordPage)
		a.Post("/resetpassword/change", a.HandleResetPasswordUpdate)
	}

	if a.LogtoEnabled() {
		a.AddHealthCheck("logto", a.CheckLogto)
		a.Get("/logto/signin", a.HandleLogtoSignin)
		a.Get("/logto/callback", a.HandleLogtoCallback)
		a.Get("/logto/signout", a.HandleLogtoSignout)
		if !s.Env.IsProduction() {
			a.Get("/logto", a.HandleLogtoPage)
		}
	}

	g := a.Group("/api/auth")
	if !a.LogtoEnabled() {
		g.Post("/signin", a.HandleAPISignin)
	}
	g.Get("/protected", mw.MustAuthenticate(a), a.HandleAPIShowUser)
	g.Post("/validate", mw.MustAuthenticate(a), a.HandleValidate)

	return a, nil
}

func DashboardRoutes(s *server.Server, authSvc auth.Runtime) error {
	d, err := dashboard.NewService(s)
	if err != nil {
		return err
	}

	d.Get("/", mw.MaybeAuthenticate(authSvc), d.HandleHomePage)

	g := s.Group("/dashboard", mw.MustAuthenticate(authSvc))
	g.Get("", d.HandleIndexPage)
	g.Get("/appointments", d.HandleAppointmentsSection)

	return nil
}

func RevenueRoutes(s *server.Server, authSvc auth.Runtime) error {
	r, err := revenue.NewService(s)
	if err != nil {
		return err
	}

	s.Get("/revenue", mw.MustAuthenticate(authSvc), r.HandleIndexPage)

	return nil
}

func ClinicsRoutes(s *server.Server, authSvc auth.Runtime) error {
	c, err := clinic.NewService(s)
	if err != nil {
		return err
	}

	g := c.Group("/clinics", mw.MustAuthenticate(authSvc))
	g.Get("/", c.HandleIndexPage)
	g.Get("/search", c.HandleIndexSearch)
	g.Get("/new", c.HandleNewPage)
	g.Get("/:id", c.HandleEditPage)
	g.Get("/:id/profilepic/:filename", c.HandleProfilePic)

	g.Post("/", c.HandleCreate)
	g.Patch("/:id", c.HandleUpdate)
	g.Delete("/:id", c.HandleDelete)

	return nil
}

func PatientRoutes(s *server.Server, authSvc auth.Runtime) error {
	p, err := patient.NewService(s)
	if err != nil {
		return err
	}

	g := p.Group("/patients", mw.MustAuthenticate(authSvc))
	g.Get("/", p.HandleIndexPage)
	g.Get("/search", p.HandleIndexSearch)

	g.Get("/new", p.HandleNewPage)
	g.Get("/:id", p.HandleEditPage)
	g.Get("/:id/profilepic/:filename", p.HandleProfilePic)

	g.Post("/", p.HandleCreate)
	g.Patch("/:id", p.HandleUpdate)
	g.Patch("/:id/removepic", p.HandleRemovePic)
	g.Delete("/:id", p.HandleDelete)

	return nil
}

func AppointmentRoutes(s *server.Server, authSvc auth.Runtime) error {
	a, err := appointment.New(s)
	if err != nil {
		return err
	}

	a.Post("/api/webhooks/twilio_delivery_status", a.HandleTwilioDeliveryStatusWebhook)

	g := a.Group("/appointments", mw.MustAuthenticate(authSvc))
	g.Get("/", a.HandleIndexPage)
	g.Get("/search", a.HandleIndexSearch)
	g.Get("/new", a.HandleNewPage)
	g.Get("/new/pricefrg/:id", a.HandlePriceFrg)
	g.Get("/:id", a.HandleEditPage)
	g.Get("/:id/open", a.HandleOpenPage)
	g.Post("/:id/start-session", a.HandleStartSession)
	g.Post("/:id/pause-session", a.HandlePauseSession)
	g.Post("/:id/save-session", a.HandleSaveSession)
	g.Post("/:id/complete", a.HandleComplete)
	g.Post("/:id/cancel", a.HandleCancel)
	g.Post("/search/clinics", a.HandleSearchClinics)
	g.Post("/search/patients", a.HandleSearchPatients)

	g.Post("/", a.HandleCreate)
	g.Patch("/:id", a.HandleUpdate)
	g.Delete("/:id", a.HandleDelete)

	patientLinks := a.Group("/p/a")
	patientLinks.Get("/:token/confirm", a.HandlePatientConfirmPage)
	patientLinks.Post("/:token/confirm", a.HandlePatientConfirm)
	patientLinks.Post("/:token/changedate", a.HandlePatientChangeDate)
	patientLinks.Get("/:token/cancel", a.HandlePatientCancelPage)
	patientLinks.Post("/:token/cancel", a.HandlePatientCancel)

	return nil
}

func AssetRoutes(s *server.Server, authSvc auth.Runtime) error {
	a, err := asset.NewService(s)
	if err != nil {
		return err
	}

	g := s.Group("/assets", mw.MustAuthenticate(authSvc))
	g.Get("/*", a.HandleShow)

	return nil
}

func ThemeRoutes(s *server.Server, authSvc auth.Runtime) error {
	t, err := theme.NewService(s)
	if err != nil {
		return err
	}

	g := s.Group("/theme", mw.MaybeAuthenticate(authSvc))
	g.Post("/toggle", t.HandleToggle)

	return nil
}

func UserRoutes(s *server.Server, authSvc auth.Runtime) error {
	u, err := user.NewService(s)
	if err != nil {
		return err
	}

	authedPages := u.Group("/profile", mw.MustAuthenticate(authSvc))
	authedPages.Get("/", u.HandleProfilePage)
	authedPages.Patch("/", u.HandleUpdateProfile)
	authedPages.Post("/avatar/preview", u.HandleProfilePicPreview)
	authedPages.Delete("/avatar", u.HandleRemoveProfilePic)
	authedPages.Get("/avatar", u.HandleProfilePic)
	authedPages.Get("/avatar/preview", u.HandleProfilePic)

	adminPages := u.Group("/admin/users", mw.MustBeAdmin(authSvc))
	adminPages.Get("/", u.HandleIndexPage)
	adminPages.Get("/search", u.HandleIndexSearch)
	adminPages.Get("/:id", u.HandleEditPage)
	adminPages.Patch("/:id", u.HandleAdminUpdateUser)
	adminPages.Patch("/:id/removepic", u.HandleAdminRemoveProfilePic)

	adminAPI := u.Group("/api/users", mw.MustBeAdmin(authSvc))
	adminAPI.Get("", u.HandleAPIUsers)

	return nil
}

func AdminRoutes(s *server.Server, authSvc auth.Runtime) error {
	a, err := admin.NewService(s)
	if err != nil {
		return err
	}

	adminPages := a.Group("/admin", mw.MustBeAdmin(authSvc))
	adminPages.Get("", a.HandleIndexPage)
	adminPages.Get("/runtime", a.HandleRuntimePage)
	adminPages.Get("/runtime/stats", a.HandleRuntimeStats)
	adminPages.Get("/runtime/charts", a.HandleRuntimeCharts)
	adminPages.Get("/health", a.HandleHealthPage)
	adminPages.Get("/health/checks", a.HandleHealthChecks)
	adminPages.Get("/health/status", a.HandleHealthStatus)
	adminPages.Get("/components", a.HandleComponentsPage)

	adminAPI := a.Group("/api/admin", mw.MustBeAdmin(authSvc))
	adminAPI.Get("/runtime", a.HandleAPIRuntime)
	adminAPI.Get("/runtime/history", a.HandleAPIRuntimeHistory)
	adminAPI.Get("/health", a.HandleAPIHealth)

	if s.AppEnv().JobsUIEnabled {
		jobsHandler := jobs.NewMonitorHandler("/admin/jobs", s.AppEnv())
		a.All("/admin/jobs/*", mw.MustBeAdmin(authSvc), mw.JobsUICSPMiddleware(), jobsHandler)
	}

	return nil
}
