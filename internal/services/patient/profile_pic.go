package patient

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/lib/picture"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const createUploadFailedMessage = "Patient created, but the picture could not be uploaded, please try again"

const createUnsupportedPicMessage = "Patient created, but we couldn't save the profile picture, use JPG or PNG"

const updateUploadFailedMessage = "Patient saved, but the picture could not be uploaded, please try again"

const unsupportedPicMessage = "Unsupported picture type, use JPG or PNG"

// attachProfilePic stores upload as the patient's new profile picture, records the
// asset that describes it and stores its path on the patient, the asset and the
// path together in one transaction. It returns the patient's picture path: the
// new one, or the current one when upload is nil or putting it failed. A
// failure is recorded on the span and returned.
func (s service) attachProfilePic(ctx context.Context, userID uint, patient models.Patient, upload *multipart.FileHeader) (string, error) {
	ctx, span := s.Trace(ctx, "patient/attachProfilePic")
	defer span.End()

	span.SetAttributes(attribute.String("patient.uid", patient.UID))

	if upload == nil {
		return patient.ProfilePic, nil
	}

	file, err := upload.Open()
	if err != nil {
		return patient.ProfilePic, failSpan(span, fmt.Errorf("open uploaded picture: %w", err))
	}
	defer func() { _ = file.Close() }()

	pic, err := picture.Inspect(file, upload.Filename, upload.Size)
	if err != nil {
		return patient.ProfilePic, failSpan(span, fmt.Errorf("check profile pic: %w", err))
	}

	asset, err := patient.NewProfilePicAsset(pic.Ext)
	if err != nil {
		return patient.ProfilePic, failSpan(span, fmt.Errorf("new profile pic asset: %w", err))
	}

	err = s.ObjectStore.Put(ctx, asset.Key, file, pic.Size, pic.ContentType)
	if err != nil {
		return patient.ProfilePic, failSpan(span, fmt.Errorf("put profile pic: %w", err))
	}

	asset.ContentType = pic.ContentType
	asset.Size = pic.Size
	asset.Width = pic.Width
	asset.Height = pic.Height

	err = s.DB.Tx(ctx, func(tx *database.AppDB) error {
		err := tx.Assets.Insert(ctx, &asset)
		if err != nil {
			return fmt.Errorf("create asset: %w", err)
		}

		p := models.Patients
		rowsAffected, err := tx.Patients.
			Where(ant.Eq(&p.UID, patient.UID), ant.Eq(&p.UserID, userID)).
			Update(ctx, ant.Set(&p.ProfilePic, asset.URL()))
		if err != nil {
			return fmt.Errorf("update patient profile pic: %w", err)
		}
		if rowsAffected != 1 {
			return ant.ErrNotFound
		}

		return nil
	})
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if deleteErr := s.ObjectStore.Delete(cleanupCtx, asset.Key); deleteErr != nil {
			span.RecordError(fmt.Errorf("delete uploaded profile pic: %w", deleteErr), trace.WithAttributes(attribute.String("object.key", asset.Key)))
		}
		return patient.ProfilePic, failSpan(span, fmt.Errorf("record profile pic: %w", err))
	}

	return asset.URL(), nil
}

// failSpan records err on span, marks the span failed and returns err.
func failSpan(span trace.Span, err error) error {
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())

	return err
}

// uploadFailureMessage returns the message for a picture that failed to attach:
// unsupported when the file is not a JPEG or PNG image, and fallback otherwise.
func uploadFailureMessage(err error, unsupported, fallback string) string {
	if errors.Is(err, picture.ErrUnsupportedType) {
		return unsupported
	}

	return fallback
}
