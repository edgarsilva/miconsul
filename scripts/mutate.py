#!/usr/bin/env python3
"""Mutation check for the Ant services and the database layer.

Each case in CASES breaks one guarantee: a user_id filter, a soft-delete
filter, a soft delete, a transaction, a query scope, a UID assignment, a
validation guard, a search trigger, the pool metrics or the seed cleanup. A
case has a stable ID, the behavior it checks, a source path, the Go function
or SQL trigger the match sits in, an exact match that must occur there exactly
once, its replacement and the packages whose tests must catch it.

The script copies the repository to a temporary directory per worker, runs
each case's packages unmutated as a baseline, then applies one case at a time
and runs `go test -count=1 -tags fts5 -failfast` on its packages with a
timeout. The working tree is never written.

Results:
    killed           a test failed
    survived         every test passed: a candidate gap
    allowlisted      survived, and the case records why it is equivalent
    build error      the mutant does not compile, so the case proves nothing
    timeout          go test ran past --timeout
    no tests         the packages have no tests
    invalid          the match is missing or ambiguous
    baseline failed  the unmutated packages already fail

The kill rate is killed / (killed + survived): equivalents and cases that
proved nothing are left out. The script exits 0 only when every case is killed
or allowlisted. It is a manual check and does not run in CI.

Usage:
    scripts/mutate.py                   run every case
    scripts/mutate.py --pkg clinic      run the cases whose ID starts with clinic.
    scripts/mutate.py --only "drop user filter"
    scripts/mutate.py --list            print the cases without running them
"""

import argparse
import os
import queue
import re
import shutil
import subprocess
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EVERY_ROW = 'ant.SQLCond("1 = 1")'
SEARCH_MIGRATION = "goose/migrations/20261031000000_global_search_docs.sql"
RETAKE_REASON = "the user is read back by UID right after, which returns the same ant.ErrNotFound"
UTC_REASON = "Ant binds every time.Time in UTC, so the stored value and the query are the same"

STATUSES = (
    "killed",
    "survived",
    "allowlisted",
    "build error",
    "timeout",
    "no tests",
    "invalid",
    "baseline failed",
)

BEHAVIORS = (
    ("no transaction", "a failed write rolls back the writes before it in the transaction"),
    ("swallow", "a failed write inside the transaction is returned and rolls the transaction back"),
    ("owner filter", "reads and writes stay inside the user's own rows"),
    ("user filter", "reads and writes stay inside the user's own rows"),
    ("read deleted", "soft-deleted rows stay hidden"),
    ("hide deleted", "soft-deleted rows stay visible where the code asks for them"),
    ("hard delete", "delete keeps the row with deleted_at set"),
    ("blank UID", "every new row gets a UID"),
    ("skip IsValid", "a record that fails IsValid is not written"),
    ("skip guard", "the guard rejects the input it names"),
    ("scope", "the scope narrows the results"),
    ("drop UTC", "times are stored in UTC"),
    ("deleted_at IS NULL", "soft-deleted rows stay hidden"),
    ("drop owner", "a new record belongs to the signed-in user"),
    ("treat no match as updated", "an update that matches no row reports ant.ErrNotFound"),
    ("write a blank", "an unsent field keeps its stored value"),
    ("expiry filter", "an expired token matches nothing"),
    ("filter", "the query keeps its filter condition"),
    ("trigger off", "search results follow the update or delete"),
)


@dataclass(frozen=True)
class Case:
    """One mutation: replace match with replace inside within, a Go function or SQL trigger of path."""

    id: str
    checks: str
    path: str
    within: str
    match: str
    replace: str
    tests: tuple[str, ...]
    allow: str = ""


@dataclass(frozen=True)
class Result:
    """The outcome of one case."""

    case: Case
    status: str
    detail: str
    seconds: float


def behavior(what: str) -> str:
    for key, text in BEHAVIORS:
        if key in what:
            return text
    raise ValueError(f"no behavior for {what!r}")


def case(case_id, path, within, what, match, replace, tests, allow="", checks=""):
    return Case(case_id, checks or behavior(what), path, within, match, replace, tests, allow)


def mutant(pkg, file, fn, what, match, replace, allow="", checks=""):
    path = f"internal/services/{pkg}/{file}"
    return case(f"{pkg}.{fn}: {what}", path, fn, what, match, replace, (f"./internal/services/{pkg}/...",), allow, checks)


def owner(pkg, file, fn, cond, what="drop user filter"):
    return mutant(pkg, file, fn, what, cond, f"ant.Or({cond}, {EVERY_ROW})")


def cond(pkg, file, fn, what, match):
    return mutant(pkg, file, fn, what, match, f"ant.Or({match}, {EVERY_ROW})")


def show_deleted(pkg, file, fn, table, handle="s.DB"):
    source = f"{handle}.{table}."
    return mutant(pkg, file, fn, f"read deleted {table.lower()}", source, f"{source}WithDeleted().")


def hide_deleted(pkg, file, fn, match):
    kept = match.replace(".WithDeleted()", "")
    return mutant(pkg, file, fn, f"hide deleted rows of `{kept}`", match, kept)


def hard_delete(pkg, file, fn):
    return mutant(pkg, file, fn, "hard delete", "Delete(ctx)", "ForceDelete(ctx)")


def no_tx(pkg, file, fn):
    return mutant(
        pkg,
        file,
        fn,
        "no transaction",
        "s.DB.Tx(",
        "func(ctx context.Context, f func(*database.AppDB) error) error { return f(s.DB.AppDB) }(",
    )


def swallow(pkg, file, fn, failure):
    return mutant(pkg, file, fn, f"swallow `{failure}`", f'return fmt.Errorf("{failure}: %w", err)', "return nil")


def blank_uid(pkg, file, fn):
    return mutant(pkg, file, fn, "blank UID", "models.NewUID()", '""')


def guard(pkg, file, fn, check, what=None, allow=""):
    return mutant(pkg, file, fn, what or f"skip guard `{check}`", check, f"false && ({check})", allow)


def always(pkg, file, fn, what, check):
    return mutant(pkg, file, fn, what, check, f"true || ({check})")


def drop(pkg, file, fn, what, match, replace=""):
    return mutant(pkg, file, fn, what, match, replace)


def utc(pkg, file, fn, match):
    return mutant(pkg, file, fn, f"drop UTC in `{match}`", match, match.replace(".UTC()", ""), UTC_REASON)


def owner_rows(pkg, file, fn, table, probe, user_id, id_name):
    return [
        owner(pkg, file, fn, f"ant.Eq(&{probe}.UserID, {user_id})"),
        show_deleted(pkg, file, fn, table),
        guard(pkg, file, fn, f'{id_name} == ""'),
    ]


def is_valid(pkg, file, fn, var):
    return mutant(pkg, file, fn, "skip IsValid", f"{var}.IsValid(); err != nil", f"{var}.IsValid(); false && err != nil")


def length_guards(pkg, file, fn, var):
    return [
        guard(pkg, file, fn, f"len({var}.Name) > 120"),
        guard(pkg, file, fn, f"len({var}.Email) > 254"),
        guard(pkg, file, fn, f"len({var}.Phone) > 40"),
    ]


def picture_rows(pkg, table, probe, owner_cond):
    file = "profile_pic.go"
    fn = "attachProfilePic"
    rows = [
        no_tx(pkg, file, fn),
        swallow(pkg, file, fn, "create asset"),
        swallow(pkg, file, fn, f"update {pkg} profile pic"),
        owner(pkg, file, fn, owner_cond),
        guard(pkg, file, fn, "rowsAffected != 1"),
    ]
    if table != "Users":
        rows.append(show_deleted(pkg, file, fn, table, handle="tx"))

    return rows


def clinic_rows():
    pkg, file = "clinic", "service.go"
    return [
        *owner_rows(pkg, file, "TakeClinicByUIDAndUserID", "Clinics", "c", "userID", "clinicID"),
        owner(pkg, file, "FindClinicsBySearchTerm", "ant.Eq(&c.UserID, cu.ID)"),
        show_deleted(pkg, file, "FindClinicsBySearchTerm", "Clinics"),
        drop(pkg, file, "FindClinicsBySearchTerm", "drop Matching scope", "Scope(c.Matching(searchTerm))."),
        guard(pkg, file, "CreateClinic", "clinic.UserID == 0"),
        is_valid(pkg, file, "CreateClinic", "clinic"),
        blank_uid(pkg, file, "CreateClinic"),
        *owner_rows(pkg, file, "UpdateClinicByID", "Clinics", "c", "userID", "clinicID"),
        is_valid(pkg, file, "UpdateClinicByID", "clinic"),
        guard(pkg, file, "UpdateClinicByID", "!exists"),
        always(pkg, file, "UpdateClinicByID", "treat no match as updated", "rowsAffected == 1"),
        owner(pkg, file, "DeleteClinicByID", "ant.Eq(&c.UserID, userID)"),
        guard(pkg, file, "DeleteClinicByID", 'clinicID == ""'),
        hard_delete(pkg, file, "DeleteClinicByID"),
        guard(pkg, file, "DeleteClinicByID", "rowsAffected != 1"),
        *owner_rows(pkg, file, "existsClinicByUIDAndUserID", "Clinics", "c", "userID", "clinicID"),
        *length_guards(pkg, file, "normalizeClinic", "clinic"),
        *picture_rows(pkg, "Clinics", "c", "ant.Eq(&c.UserID, userID)"),
        mutant(pkg, "inputs.go", "toClinic", "drop owner", "UserID:    userID,", "UserID:    0,"),
    ]


def patient_rows():
    pkg, file = "patient", "service.go"
    last = "FindLastAppointmentsByPatient"
    return [
        *owner_rows(pkg, file, "TakePatientByUIDAndUserID", "Patients", "p", "userID", "patientID"),
        owner(pkg, file, "FindPatientsBySearchTerm", "ant.Eq(&p.UserID, cu.ID)"),
        show_deleted(pkg, file, "FindPatientsBySearchTerm", "Patients"),
        drop(pkg, file, "FindPatientsBySearchTerm", "drop Matching scope", "Scope(p.Matching(searchTerm))."),
        owner(pkg, file, last, "ant.Eq(&a.UserID, userID)"),
        mutant(
            pkg,
            file,
            last,
            "read deleted appointments",
            "s.DB.Appointments.",
            "s.DB.Appointments.WithDeleted().",
            "a deleted row only matches when its booked_at equals the live maximum, which is the value returned anyway",
        ),
        cond(pkg, file, last, "drop done status filter", "ant.Eq(&a.Status, models.AppointmentDone)"),
        drop(pkg, file, last, "drop latest user filter", "latest.user_id = appointments.user_id", "1 = 1"),
        drop(pkg, file, last, "drop latest deleted_at IS NULL", "AND latest.deleted_at IS NULL"),
        guard(pkg, file, "CreatePatient", "patient.UserID == 0"),
        is_valid(pkg, file, "CreatePatient", "patient"),
        blank_uid(pkg, file, "CreatePatient"),
        *owner_rows(pkg, file, "UpdatePatientByID", "Patients", "p", "userID", "patientID"),
        is_valid(pkg, file, "UpdatePatientByID", "patient"),
        guard(pkg, file, "UpdatePatientByID", "!exists"),
        always(pkg, file, "UpdatePatientByID", "treat no match as updated", "rowsAffected == 1"),
        owner(pkg, file, "DeletePatientByID", "ant.Eq(&p.UserID, userID)"),
        guard(pkg, file, "DeletePatientByID", 'patientID == ""'),
        hard_delete(pkg, file, "DeletePatientByID"),
        guard(pkg, file, "DeletePatientByID", "rowsAffected != 1"),
        *owner_rows(pkg, file, "ClearPatientProfilePic", "Patients", "p", "userID", "patientID"),
        guard(pkg, file, "ClearPatientProfilePic", "!exists"),
        always(pkg, file, "ClearPatientProfilePic", "treat no match as updated", "rowsAffected == 1"),
        *owner_rows(pkg, file, "existsPatientByUIDAndUserID", "Patients", "p", "userID", "patientID"),
        *length_guards(pkg, file, "normalizePatient", "patient"),
        *picture_rows(pkg, "Patients", "p", "ant.Eq(&p.UserID, userID)"),
        mutant(pkg, "inputs.go", "toPatient", "drop owner", "UserID:            userID,", "UserID:            0,"),
    ]


def user_rows():
    pkg, file = "user", "service.go"
    return [
        mutant(
            pkg,
            file,
            "FindUsersBySearchTerm",
            "drop search filter",
            "ant.SQLCond(`(name LIKE ? ESCAPE '\\' OR email LIKE ? ESCAPE '\\')`, pattern, pattern)",
            'ant.SQLCond("? = ?", pattern, pattern)',
        ),
        guard(pkg, file, "TakeUserByUID", 'UID == ""'),
        guard(pkg, file, "UpdateUserProfileByUID", 'userUID == ""'),
        owner(pkg, file, "UpdateUserProfileByUID", "ant.Eq(&models.Users.UID, userUID)"),
        guard(pkg, file, "UpdateUserProfileByUID", "rowsAffected != 1", allow=RETAKE_REASON),
        guard(pkg, file, "RemoveProfilePicByUID", 'userUID == ""'),
        owner(pkg, file, "RemoveProfilePicByUID", "ant.Eq(&u.UID, userUID)"),
        guard(pkg, file, "RemoveProfilePicByUID", "rowsAffected != 1", allow=RETAKE_REASON),
        always(pkg, file, "userProfileAssignments", "write a blank email", 'updates.Email != ""'),
        always(pkg, file, "userProfileAssignments", "write a blank locale", 'updates.Locale != ""'),
        guard(pkg, file, "normalizeUserWriteInput", 'user.Name == ""'),
        *length_guards(pkg, file, "normalizeUserWriteInput", "user"),
        *picture_rows(pkg, "Users", "u", "ant.Eq(&u.ID, user.ID)"),
        guard(pkg, "profile_pic.go", "putProfilePicPreview", 'user.UID == ""'),
    ]


def asset_rows():
    pkg, file, fn = "asset", "service.go", "CanViewAsset"
    return [
        owner(pkg, file, fn, "ant.Eq(&c.UserID, user.ID)", "drop clinic owner filter"),
        owner(pkg, file, fn, "ant.Eq(&p.UserID, user.ID)", "drop patient owner filter"),
        mutant(pkg, file, fn, "read deleted clinics", "s.DB.Clinics.", "s.DB.Clinics.WithDeleted()."),
        mutant(pkg, file, fn, "read deleted patients", "s.DB.Patients.", "s.DB.Patients.WithDeleted()."),
        guard(pkg, file, fn, "asset.OwnerID == user.ID"),
        guard(pkg, file, fn, "user.Role == models.UserRoleAdmin"),
    ]


def dashboard_rows():
    pkg, file = "dashboard", "service.go"
    return [
        owner(pkg, file, "FavoriteClinic", "ant.Eq(&cl.UserID, userID)"),
        show_deleted(pkg, file, "FavoriteClinic", "Clinics"),
        owner(pkg, file, "FindAppointmentsBy", "ant.Eq(&a.UserID, userID)"),
        show_deleted(pkg, file, "FindAppointmentsBy", "Appointments"),
        drop(pkg, file, "FindAppointmentsBy", "drop BookedIn scope", "a.BookedIn(timeframe), "),
        drop(pkg, file, "FindAppointmentsBy", "drop WithStatus scope", ", a.WithStatus(statuses...)"),
        owner(pkg, file, "FindFeedEventsByUserID", "ant.Eq(&a.UserID, userID)"),
        hide_deleted(pkg, file, "FindFeedEventsByUserID", "s.DB.Appointments.WithDeleted()"),
        owner(pkg, file, "CalcPatientStats", "ant.Eq(&p.UserID, cu.ID)"),
        show_deleted(pkg, file, "CalcPatientStats", "Patients"),
        owner(pkg, file, "CalcAppointmentStats", "ant.Eq(&a.UserID, cu.ID)"),
        show_deleted(pkg, file, "CalcAppointmentStats", "Appointments"),
        owner(pkg, file, "CalcMonthRevenue", "ant.Eq(&a.UserID, cu.ID)"),
        show_deleted(pkg, file, "CalcMonthRevenue", "Appointments"),
        cond(pkg, file, "CalcMonthRevenue", "drop done status filter", "ant.Eq(&a.Status, models.AppointmentDone)"),
        utc(pkg, file, "startOfMonthUTC", "models.DefaultTimezone)).UTC()"),
        utc(pkg, file, "sumRevenue", "start.UTC()"),
        utc(pkg, file, "sumRevenue", "end.UTC()"),
        show_deleted(pkg, file, "findAppointmentRelations", "Patients"),
        show_deleted(pkg, file, "findAppointmentRelations", "Clinics"),
    ]


def revenue_rows():
    pkg, file = "revenue", "service.go"
    return [
        guard(pkg, file, "Report", "!slices.ContainsFunc(monthStarts[:reportMonths], selected.Equal)"),
        owner(pkg, file, "doneAppointments", "ant.Eq(&a.UserID, userID)"),
        show_deleted(pkg, file, "doneAppointments", "Appointments"),
        cond(pkg, file, "doneAppointments", "drop done status filter", "ant.Eq(&a.Status, models.AppointmentDone)"),
        utc(pkg, file, "doneAppointments", "start.UTC()"),
        utc(pkg, file, "doneAppointments", "end.UTC()"),
        owner(pkg, file, "namePatients", "ant.Eq(&p.UserID, userID)"),
        hide_deleted(pkg, file, "namePatients", "s.DB.Patients.WithDeleted()"),
        owner(pkg, file, "nameClinics", "ant.Eq(&c.UserID, userID)"),
        hide_deleted(pkg, file, "nameClinics", "s.DB.Clinics.WithDeleted()"),
    ]


def appointment_rows():
    pkg, file = "appointment", "service.go"
    take = "TakeAppointmentByUIDAndUserID"
    find = "FindAppointmentsBy"
    rows = [
        *owner_rows(pkg, file, "TakePatientByUIDAndUserID", "Patients", "p", "userID", "patientUID"),
        *owner_rows(pkg, file, "TakeClinicByUIDAndUserID", "Clinics", "c", "userID", "clinicUID"),
        guard(pkg, file, "CreateAppointment", "!appointment.Status.IsValid()"),
        guard(pkg, file, "CreateAppointment", "appointment.UserID == 0"),
        guard(pkg, file, "CreateAppointment", "appointment.ClinicID == 0"),
        guard(pkg, file, "CreateAppointment", "appointment.PatientID == 0"),
        blank_uid(pkg, file, "CreateAppointment"),
        utc(pkg, file, "CreateAppointment", "appointment.BookedAt.UTC()"),
        *owner_rows(pkg, file, take, "Appointments", "a", "userID", "appointmentUID"),
        guard(pkg, file, take, "appointment.Patient.ID == 0"),
        mutant(pkg, file, take, "hide deleted patient", "findAppointmentRelations(ctx, loaded, true)", "findAppointmentRelations(ctx, loaded, false)"),
        guard(pkg, file, "UpdateAppointmentByID", 'appointmentID == ""'),
        guard(pkg, file, "UpdateAppointmentByID", "updates.ClinicID == 0"),
        guard(pkg, file, "UpdateAppointmentByID", "updates.PatientID == 0"),
        guard(pkg, file, "CompleteAppointmentByID", 'appointmentID == ""'),
        guard(pkg, file, "CompleteAppointmentByID", "!updates.Status.IsValid()"),
        guard(pkg, file, "UpdateAppointmentSessionByID", 'appointmentID == ""'),
        guard(pkg, file, "StartAppointmentSessionByID", 'appointmentID == ""'),
        guard(pkg, file, "PauseAppointmentSessionByID", 'appointmentID == ""'),
        guard(pkg, file, "CancelAppointmentByID", 'appointmentID == ""'),
        guard(pkg, file, "CancelAppointmentByID", "!updates.Status.IsValid()"),
        owner(pkg, file, "applyAppointmentUpdates", "ant.Eq(&a.UserID, userID)"),
        show_deleted(pkg, file, "applyAppointmentUpdates", "Appointments"),
        guard(pkg, file, "applyAppointmentUpdates", "rowsAffected != 1"),
        guard(pkg, file, "DeleteAppointmentByID", 'appointmentID == ""'),
        owner(pkg, file, "DeleteAppointmentByID", "ant.Eq(&a.UserID, userID)"),
        hard_delete(pkg, file, "DeleteAppointmentByID"),
        guard(pkg, file, "DeleteAppointmentByID", "rowsAffected != 1"),
        guard(pkg, file, "TakeAppointmentByToken", 'token == ""'),
        cond(pkg, file, "TakeAppointmentByToken", "drop link expiry filter", "ant.Gt(&a.BookedAt, patientLinkValidAfter())"),
        show_deleted(pkg, file, "TakeAppointmentByToken", "Appointments"),
        guard(pkg, file, "ConfirmAppointment", "appointment.Status == models.AppointmentConfirmed"),
        guard(pkg, file, "CancelAppointment", "appointment.Status == models.AppointmentCanceled"),
        guard(
            pkg,
            file,
            "recordFeedEvent",
            "appointment.Patient.ID == 0",
            allow="TakeAppointmentByUIDAndUserID already returns ErrAppointmentPatientMissing for a missing patient",
        ),
        blank_uid(pkg, file, "recordFeedEvent"),
        owner(pkg, file, find, "ant.Eq(&a.UserID, userID)"),
        show_deleted(pkg, file, find, "Appointments"),
        hide_deleted(pkg, file, find, "s.DB.Patients.WithDeleted()"),
        hide_deleted(pkg, file, find, "s.DB.Clinics.WithDeleted()"),
        drop(pkg, file, find, "drop BookedIn scope", "a.BookedIn(f.Timeframe), "),
        drop(pkg, file, find, "drop WithStatus scope", ", a.WithStatus(f.Statuses...)"),
        guard(
            pkg,
            file,
            find,
            "len(patientIDs) == 0 && len(clinicIDs) == 0",
            allow="ant.In with no values matches nothing, so the query returns the same empty list",
        ),
        owner(pkg, file, "setAppointmentStatus", "ant.Eq(&a.Status, appointment.Status)", "drop loaded status filter"),
        guard(pkg, file, "setAppointmentStatus", "rowsAffected != 1"),
        guard(pkg, file, "recordPatientFeedEvent", "appointment.Patient.ID == 0"),
        blank_uid(pkg, file, "recordPatientFeedEvent"),
        hide_deleted(pkg, file, "findAppointmentRelations", "patientQuery.WithDeleted()"),
        show_deleted(pkg, file, "findAppointmentRelations", "Patients"),
        show_deleted(pkg, file, "findAppointmentRelations", "Clinics"),
    ]
    for fn, table, probe in [
        ("findPatientIDsBySearchTerm", "Patients", "p"),
        ("findClinicIDsBySearchTerm", "Clinics", "c"),
        ("FindClinicsBySearchTerm", "Clinics", "c"),
        ("FindPatientsBySearchTerm", "Patients", "p"),
    ]:
        rows += [
            owner(pkg, file, fn, f"ant.Eq(&{probe}.UserID, userID)"),
            show_deleted(pkg, file, fn, table),
            drop(pkg, file, fn, "drop Matching scope", f"Scope({probe}.Matching(searchTerm))."),
        ]
    for fn, table, probe in [
        ("FindRecentClinicsByUserID", "Clinics", "c"),
        ("FindRecentPatientsByUserID", "Patients", "p"),
    ]:
        rows += [
            owner(pkg, file, fn, f"ant.Eq(&{probe}.UserID, userID)"),
            show_deleted(pkg, file, fn, table),
        ]
    rows += [
        owner(pkg, "handlers.go", "PatientForStartPage", "ant.Eq(&p.UserID, userID)"),
        show_deleted(pkg, "handlers.go", "PatientForStartPage", "Patients"),
        show_deleted(pkg, "handlers.go", "PatientForStartPage", "Appointments"),
        cond(pkg, "handlers.go", "PatientForStartPage", "drop done status filter", "ant.Eq(&a.Status, models.AppointmentDone)"),
        show_deleted(pkg, "jobs.go", "takeAppointmentByUID", "Appointments"),
        cond(pkg, "jobs.go", "findAppointmentsDueForReminder", "drop awaiting status filter", "ant.In(&a.Status, models.AwaitingVisitStatuses...)"),
        show_deleted(pkg, "jobs.go", "findAppointmentsDueForReminder", "Appointments"),
        drop(pkg, "jobs.go", "notificationSentAnyMedium", "drop Of scope", "Scope(n.Of(appointment))."),
        drop(pkg, "jobs.go", "notificationSentSince", "drop Of scope", "Scope(n.Of(appointment))."),
        blank_uid(pkg, "notifications.go", "appendNotification"),
        guard(pkg, "notifications.go", "appendNotification", 'notification.NotifiableID == ""'),
        mutant(pkg, "inputs.go", "toAppointment", "drop owner", "UserID:       userID,", "UserID:       0,"),
        utc(pkg, "updates.go", "(u appointmentUpdates) assignments", "u.BookedAt.UTC()"),
        utc(pkg, "updates.go", "(u appointmentUpdates) assignments", "u.RescheduledAt.UTC()"),
    ]

    return rows


def auth_rows():
    pkg, file = "auth", "service.go"
    expiry = "drop expiry filter"
    return [
        blank_uid(pkg, file, "createUser"),
        guard(pkg, file, "validatePassword", "len(pwd) < 8"),
        guard(pkg, file, "validatePassword", '!strings.ContainsAny(pwd, "1234567890")'),
        guard(pkg, file, "validatePassword", '!strings.ContainsAny(pwd, "!@#$%^&*().-_ ")'),
        guard(pkg, file, "authenticateCredentials", 'user.ConfirmEmailToken != ""'),
        cond(pkg, file, "updateUserPassword", "drop reset token filter", "ant.Eq(&u.ResetToken, token)"),
        mutant(pkg, file, "updateUserPassword", expiry, '"reset_token_expires_at > ?"', '"? IS NOT NULL"'),
        guard(pkg, file, "updateUserPassword", "rowsAffected != 1"),
        cond(pkg, file, "updateUserConfirmToken", "drop email filter", "ant.Eq(&u.Email, email)"),
        guard(pkg, file, "updateUserConfirmToken", "rowsAffected != 1"),
        owner(pkg, file, "updateUserResetToken", "ant.Eq(&u.ID, userID)"),
        guard(pkg, file, "updateUserResetToken", "rowsAffected != 1"),
        mutant(pkg, file, "takeUserByConfirmToken", expiry, '"confirm_email_expires_at > ?"', '"? IS NOT NULL"'),
        cond(pkg, file, "clearUserConfirmToken", "drop confirm token filter", "ant.Eq(&u.ConfirmEmailToken, token)"),
        mutant(pkg, file, "clearUserConfirmToken", expiry, '"confirm_email_expires_at > ?"', '"? IS NOT NULL"'),
        mutant(pkg, file, "resetPasswordVerifyToken", expiry, "reset_token_expires_at > ?", "? IS NOT NULL"),
        blank_uid(pkg, file, "saveLogtoUser"),
        owner(pkg, file, "saveLogtoUser", "ant.Eq(&u.ID, user.ID)"),
        guard(pkg, "local_strategy.go", "DecodeAuthSnapshotQuery", 'sa.Token == ""'),
        guard(pkg, "local_strategy.go", "DecodeAuthSnapshotQuery", 'sa.UserUID == ""'),
        guard(pkg, "local_strategy.go", "DecodeAuthSnapshotQuery", "sa.UserID == 0"),
        guard(pkg, "jwt.go", "decodeJWTToken", 'claims.UID == ""'),
        guard(pkg, "api_handlers.go", "HandleAPISignin", 'input.Email == ""'),
        guard(pkg, "api_handlers.go", "HandleAPISignin", 'input.Password == ""'),
    ]


def trigger_off(trigger, tests):
    return case(
        f"search.{trigger}: trigger off",
        SEARCH_MIGRATION,
        trigger,
        "trigger off",
        "\nBEGIN",
        " WHEN 0\nBEGIN",
        tests,
    )


def platform_rows():
    database = ("./internal/database",)
    seeder = ("./internal/database/seeder",)
    clinic = ("./internal/services/clinic/...",)
    patient = ("./internal/services/patient/...",)
    return [
        case(
            "database.New: skip pool metrics",
            "internal/database/database.go",
            "New",
            "skip pool metrics",
            "otelsql.ReportDBStatsMetrics(pool)",
            "_ = otelsql.ReportDBStatsMetrics",
            database,
            checks="database.New reports the go.sql.connections_* pool metrics",
        ),
        case(
            "database.New: ignore a failed ping",
            "internal/database/database.go",
            "New",
            "ignore a failed ping",
            '\t\t_ = pool.Close()\n\t\treturn nil, fmt.Errorf("database: ping sqlite: %w", err)',
            "\t\t_ = err",
            database,
            checks="database.New fails on an SQLite path it cannot open",
        ),
        case(
            "database.New: wait for a locked database without the ping timeout",
            "internal/database/database.go",
            "New",
            "ping timeout",
            "pingWithin(pool, pingTimeout)",
            "pingWithin(pool, time.Hour)",
            database,
            checks="database.New gives up on a locked database after the ping timeout",
        ),
        case(
            "database.pingWithin: never time out",
            "internal/database/database.go",
            "pingWithin",
            "ping timeout",
            "timer := time.NewTimer(timeout)",
            "timer := time.NewTimer(time.Hour)",
            database,
            checks="pingWithin returns ErrPingTimeout while the driver waits for a lock",
        ),
        case(
            "user.ProfilePicPath: add a cache-buster",
            "internal/models/user.go",
            "ProfilePicPath",
            "cache-buster",
            "return u.ProfilePic",
            'return u.ProfilePic + "?v=1"',
            ("./internal/models", "./internal/views"),
            checks="a user's avatar source is the stored picture, unchanged",
        ),
        case(
            "seeder.seedFeedEvents: hide deleted rows of `db.Appointments`",
            "internal/database/seeder/seeder.go",
            "seedFeedEvents",
            "hide deleted",
            "db.Appointments.WithDeleted()",
            "db.Appointments",
            seeder,
            checks="reseeding deletes the feed events of soft-deleted appointments",
        ),
        case(
            "seeder.seedFeedEvents: drop owner filter of the cleanup",
            "internal/database/seeder/seeder.go",
            "seedFeedEvents",
            "owner filter",
            "WithDeleted().Where(ant.Eq(&a.UserID, owner.ID))",
            f"WithDeleted().Where(ant.Or(ant.Eq(&a.UserID, owner.ID), {EVERY_ROW}))",
            seeder,
            checks="reseeding deletes only the owner's feed events",
        ),
        trigger_off("trgr_update_clinics_on_gfts", clinic),
        trigger_off("trgr_delete_clinics_on_gfts", clinic),
        trigger_off("trgr_update_patients_on_gfts", patient),
        trigger_off("trgr_delete_patients_on_gfts", patient),
        trigger_off("trgr_update_global_search_docs_on_gfts", clinic + patient),
        trigger_off("trgr_delete_global_search_docs_on_gfts", clinic + patient),
    ]


CASES = [
    *user_rows(),
    *clinic_rows(),
    *patient_rows(),
    *appointment_rows(),
    *auth_rows(),
    *dashboard_rows(),
    *revenue_rows(),
    *asset_rows(),
    *platform_rows(),
]


class InvalidCase(Exception):
    """A case whose match is missing or ambiguous."""


def region(text: str, path: str, within: str) -> tuple[int, int]:
    if path.endswith(".sql"):
        pattern = re.compile(r"^CREATE TRIGGER " + re.escape(within) + r"\b", re.M)
        closing = "\nEND;"
    else:
        head = re.escape(within) if within.startswith("(") else r"(\([^)]*\) )?" + re.escape(within)
        pattern = re.compile(r"^func " + head + r"(\[[^\]]*\])?\(", re.M)
        closing = "\n}\n"
    found = list(pattern.finditer(text))
    if len(found) != 1:
        raise InvalidCase(f"{within} found {len(found)} times in {path}")
    start = found[0].start()
    end = text.find(closing, start)
    if end == -1:
        raise InvalidCase(f"{within} has no end in {path}")

    return start, end + len(closing)


def apply(text: str, c: Case) -> str:
    start, end = region(text, c.path, c.within)
    body = text[start:end]
    count = body.count(c.match)
    if count != 1:
        raise InvalidCase(f"match found {count} times in {c.within}")

    return text[:start] + body.replace(c.match, c.replace) + text[end:]


def invalid_reason(c: Case) -> str:
    try:
        apply((ROOT / c.path).read_text(), c)
    except (InvalidCase, OSError) as err:
        return str(err)

    return ""


def copy_repo(dest: Path) -> None:
    listed = subprocess.run(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
        cwd=ROOT,
        check=True,
        capture_output=True,
    ).stdout.decode()
    for rel in filter(None, listed.split("\0")):
        src = ROOT / rel
        if not src.exists() and not src.is_symlink():
            continue
        target = dest / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        if src.is_symlink():
            os.symlink(os.readlink(src), target)
        else:
            shutil.copy2(src, target)


def run_tests(repo: Path, tests: tuple[str, ...], timeout: int) -> tuple[str, str]:
    command = ["go", "test", "-count=1", "-tags", "fts5", "-failfast", *tests]
    try:
        done = subprocess.run(command, cwd=repo, capture_output=True, text=True, timeout=timeout)
    except subprocess.TimeoutExpired:
        return "timeout", f"over {timeout}s"
    output = done.stdout + done.stderr
    if done.returncode == 0:
        if not re.search(r"^ok\s", output, re.M):
            return "no tests", ""
        return "survived", ""
    if "[build failed]" in output or "[setup failed]" in output:
        return "build error", ""
    failed = re.search(r"--- FAIL: (\S+)", output)
    if failed:
        return "killed", failed.group(1)
    if "panic:" in output:
        return "killed", "panic"

    return "killed", "go test failed"


def run_case(c: Case, copies: "queue.Queue[Path]", timeout: int) -> Result:
    repo = copies.get()
    path = repo / c.path
    original = path.read_text()
    started = time.monotonic()
    try:
        path.write_text(apply(original, c))
        status, detail = run_tests(repo, c.tests, timeout)
    finally:
        path.write_text(original)
        copies.put(repo)
    if status == "survived" and c.allow:
        status, detail = "allowlisted", c.allow
    elif status == "killed" and c.allow:
        detail = f"{detail}; the allow reason is stale"

    return Result(c, status, detail, time.monotonic() - started)


def run_baseline(tests: tuple[str, ...], copies: "queue.Queue[Path]", timeout: int) -> tuple[tuple[str, ...], str]:
    repo = copies.get()
    try:
        status, _ = run_tests(repo, tests, timeout)
    finally:
        copies.put(repo)

    return tests, status


def print_table(results: list[Result]) -> None:
    width = max(len(r.case.id) for r in results)
    for r in results:
        print(f"{r.status:<15} {r.case.id:<{width}}  {r.seconds:5.1f}s  {r.detail}")


def print_summary(results: list[Result]) -> None:
    counts = {s: sum(r.status == s for r in results) for s in STATUSES}
    scored = counts["killed"] + counts["survived"]
    rate = f"{100 * counts['killed'] / scored:.1f}%" if scored else "n/a"
    print(f"\n{len(results)} cases, kill rate {rate} ({counts['killed']} of {scored}, equivalents left out)")
    print(", ".join(f"{counts[s]} {s}" for s in STATUSES))


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--pkg", action="append", help="run only the cases whose ID starts with this prefix and a dot")
    parser.add_argument("--only", help="run only cases whose ID contains this text")
    parser.add_argument("--jobs", "-j", type=int, default=min(6, os.cpu_count() or 1))
    parser.add_argument("--timeout", type=int, default=600, help="seconds per go test run")
    parser.add_argument("--list", action="store_true", help="print the cases and exit")
    args = parser.parse_args()

    ids = [c.id for c in CASES]
    duplicates = sorted({i for i in ids if ids.count(i) > 1})
    if duplicates:
        print(f"mutate: duplicate case IDs: {duplicates}", file=sys.stderr)
        return 2

    selected = [
        c
        for c in CASES
        if (not args.pkg or any(c.id.startswith(p + ".") for p in args.pkg)) and (not args.only or args.only in c.id)
    ]
    if args.list:
        for c in selected:
            allow = f"  [allow: {c.allow}]" if c.allow else ""
            invalid = invalid_reason(c)
            invalid = f"  [invalid: {invalid}]" if invalid else ""
            print(f"{c.id}  ({c.path}) checks: {c.checks}{allow}{invalid}")
        return 0
    if not selected:
        print("mutate: no case matches", file=sys.stderr)
        return 2

    results = []
    runnable = []
    for c in selected:
        reason = invalid_reason(c)
        if reason:
            results.append(Result(c, "invalid", reason, 0.0))
        else:
            runnable.append(c)

    jobs = max(1, min(args.jobs, len(runnable) or 1))
    with tempfile.TemporaryDirectory(prefix="miconsul-mutate-") as tmp:
        copies: "queue.Queue[Path]" = queue.Queue()
        for i in range(jobs):
            repo = Path(tmp) / f"w{i}"
            copy_repo(repo)
            copies.put(repo)

        with ThreadPoolExecutor(max_workers=jobs) as pool:
            targets = sorted({c.tests for c in runnable})
            baseline = dict(pool.map(lambda tests: run_baseline(tests, copies, args.timeout), targets))
            red = [c for c in runnable if baseline[c.tests] != "survived"]
            results += [Result(c, "baseline failed", baseline[c.tests], 0.0) for c in red]
            green = [c for c in runnable if baseline[c.tests] == "survived"]
            results += pool.map(lambda c: run_case(c, copies, args.timeout), green)

    order = {c.id: i for i, c in enumerate(selected)}
    results.sort(key=lambda r: order[r.case.id])
    print_table(results)
    print_summary(results)

    return 0 if all(r.status in ("killed", "allowlisted") for r in results) else 1


if __name__ == "__main__":
    sys.exit(main())
