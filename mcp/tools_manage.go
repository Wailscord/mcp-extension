package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Wailscord/app/sdk"
)

func listExtensions(ctx context.Context, s *session, _ noInput) (any, error) {
	if !s.policy().ClassAccess(ClassSettings).Read {
		return nil, notFound("settings")
	}
	found, err := s.e.h.Extensions(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"extensions": found}, nil
}

type extensionIn struct {
	ID       string         `json:"id" jsonschema:"extension ID from list_extensions"`
	Enabled  *bool          `json:"enabled,omitempty" jsonschema:"turns the extension on or off"`
	Settings map[string]any `json:"settings,omitempty" jsonschema:"new values by setting key"`
}

func updateExtension(ctx context.Context, s *session, in extensionIn) (any, error) {
	if in.Enabled == nil && len(in.Settings) == 0 {
		return nil, errors.New("set enabled or settings")
	}
	access := s.policy().ClassAccess(ClassSettings)
	if !access.Read {
		return nil, notFound("settings")
	}
	found, err := s.e.h.Extensions(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(found, func(e sdk.InstalledExtension) bool { return e.ID == in.ID })
	if i < 0 {
		return nil, notFound("extension")
	}
	for key := range in.Settings {
		j := slices.IndexFunc(found[i].Settings, func(setting sdk.Setting) bool { return setting.Key == key })
		if j < 0 {
			return nil, fmt.Errorf("%s has no setting %q", in.ID, key)
		}
		if found[i].Settings[j].Type == sdk.SettingSecret {
			return nil, fmt.Errorf("only the user can change the secret setting %q", key)
		}
	}
	held, err := s.authorize(ctx, s.actionMode(access.Write, "update_extension"), "write access to settings", "update_extension", in)
	if held != nil || err != nil {
		return held, err
	}
	for _, key := range slices.Sorted(maps.Keys(in.Settings)) {
		if err := s.e.h.ChangeExtension(ctx, in.ID, key, in.Settings[key]); err != nil {
			return nil, err
		}
	}
	if in.Enabled != nil {
		if err := s.e.h.EnableExtension(ctx, in.ID, *in.Enabled); err != nil {
			return nil, err
		}
	}
	return map[string]any{"id": in.ID, "saved": true}, nil
}
