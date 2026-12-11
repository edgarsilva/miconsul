package asset

import (
	"errors"

	"miconsul/internal/lib/objstore"

	"github.com/gofiber/fiber/v3"
	"github.com/skudra-go/ant"
)

// HandleShow serves the file of the asset whose key is the rest of the path to
// the users who may see it. Everyone else gets a 404.
// GET: /assets/*
func (s *service) HandleShow(c fiber.Ctx) error {
	key := c.Params("*", "")

	asset, err := s.TakeAssetByKey(c.Context(), key)
	if errors.Is(err, ant.ErrNotFound) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if err != nil {
		return c.SendStatus(fiber.StatusInternalServerError)
	}

	allowed, err := s.CanViewAsset(c.Context(), s.CurrentUser(c), asset)
	if err != nil {
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	if !allowed {
		return c.SendStatus(fiber.StatusNotFound)
	}

	obj, err := s.ObjectStore.Get(c.Context(), asset.Key)
	if errors.Is(err, objstore.ErrNotFound) || errors.Is(err, objstore.ErrInvalidKey) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if err != nil {
		return c.SendStatus(fiber.StatusInternalServerError)
	}

	return s.SendObject(c, obj)
}
