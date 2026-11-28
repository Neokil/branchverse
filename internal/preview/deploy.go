package preview

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"unicode/utf8"

	"github.com/Neokil/branchverse/internal/stack"
)

const maxMessageLength = 1000

// commitPattern matches full and shortened commit IDs.
var commitPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

// The functions in this file change previews. They only run in the queue, which
// lets one of them at a time work on a preview.

// apply brings one preview in line with its target.
func (s *Service) apply(target Target) {
	if s.ctx.Err() != nil {
		return
	}
	p, err := s.repo.Get(s.ctx, target.Name)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.logger.Error("read preview", "preview", target.Name, "error", err)
		return
	}
	if err != nil || p.Commit != target.Commit || p.Status == StatusRemoving {
		p.Status, p.Message = StatusPending, ""
	}
	p.Target = target
	if err := s.repo.Save(s.ctx, p); err != nil {
		s.logger.Error("save preview", "preview", p.Name, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, s.config.DeployTimeout)
	defer cancel()
	status, message := s.deploy(ctx, &p)
	s.record(&p, status, message)
}

// retire removes a preview that is no longer wanted.
func (s *Service) retire(name string) {
	if s.ctx.Err() != nil {
		return
	}
	p, err := s.repo.Get(s.ctx, name)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			s.logger.Error("read preview", "preview", name, "error", err)
		}
		return
	}
	s.record(&p, StatusRemoving, "")
	ctx, cancel := context.WithTimeout(s.ctx, s.config.DeployTimeout)
	defer cancel()
	if err := s.engine.Remove(ctx, Project(name), edgeNetwork(name)); err != nil {
		s.record(&p, StatusRemoving, "Removal failed and will be retried: "+err.Error())
		return
	}
	if err := s.repo.Delete(s.ctx, name); err != nil {
		s.logger.Error("delete preview", "preview", name, "error", err)
		return
	}
	s.logger.Info("preview removed", "preview", name)
}

// deploy starts or updates the containers of a preview and returns the
// resulting status and message. It notes what it deployed on p.
func (s *Service) deploy(ctx context.Context, p *Preview) (Status, string) {
	switch {
	case p.Conflict != "":
		return StatusFailed, p.Conflict
	case p.Waiting != "":
		return StatusWaiting, p.Waiting
	}

	file := s.config.ComposeFile
	raw, err := s.source.File(ctx, p.Commit, file)
	if errors.Is(err, ErrFileNotFound) {
		return StatusWaiting, fmt.Sprintf("%s does not contain %s.", p.Ref, file)
	}
	if err != nil {
		return p.Status, fmt.Sprintf("Could not read %s: %v", file, err)
	}
	image := s.config.Image + ":" + p.Tag
	model, err := s.render(raw, p.Target, image)
	if err != nil {
		return StatusFailed, fmt.Sprintf("Invalid %s: %v", file, err)
	}

	if p.ResetRequested || p.Status == StatusPending {
		s.record(p, StatusDeploying, "")
	}
	if p.ResetRequested {
		if err := s.reset(ctx, p); err != nil {
			return StatusFailed, "Reset failed: " + err.Error()
		}
	}

	project := Project(p.Name)
	if err := s.engine.Write(project, model.Config); err != nil {
		return StatusFailed, err.Error()
	}
	pullErr := s.engine.Pull(ctx, project, model.AppServices)
	if pullErr != nil && p.DeployedAt == nil {
		if errors.Is(pullErr, ErrImageNotFound) {
			return StatusWaiting, fmt.Sprintf("Waiting for the image tagged %q to be pushed.", p.Tag)
		}
		return StatusFailed, "Pulling the image failed: " + pullErr.Error()
	}
	if p.Status == StatusWaiting {
		s.record(p, StatusDeploying, "")
	}
	if err := s.engine.Up(ctx, project); err != nil {
		return StatusFailed, "Starting failed: " + err.Error()
	}
	if err := s.engine.Attach(ctx, edgeNetwork(p.Name)); err != nil {
		return StatusFailed, "Connecting to the preview failed: " + err.Error()
	}

	imageID, err := s.engine.ImageIDs(ctx, project)
	if err != nil {
		s.logger.Warn("read image ids", "preview", p.Name, "error", err)
		imageID = p.ImageID
	}
	if p.DeployedAt == nil || p.DeployedCommit != p.Commit || p.ImageID != imageID {
		now := s.now().UTC()
		p.DeployedAt = &now
	}
	p.DeployedCommit, p.ImageID, p.WebPort = p.Commit, imageID, model.WebPort
	p.ImageRevision = s.imageRevision(ctx, p, image)

	if pullErr != nil {
		return StatusRunning, "Running, but checking for a newer image failed: " + pullErr.Error()
	}
	return StatusRunning, ""
}

// render turns the Compose file of the repository into the model to execute.
func (s *Service) render(raw []byte, target Target, image string) (stack.Stack, error) {
	return stack.Render(raw, stack.Options{
		Variables: map[string]string{
			stack.TagVariable:      target.Tag,
			stack.AppImageVariable: image,
			"BRANCHVERSE_NAME":     target.Name,
			"BRANCHVERSE_HOST":     target.Name + "." + s.config.Domain,
			"BRANCHVERSE_URL":      s.URL(target.Name),
		},
		Alias:       Project(target.Name),
		EdgeNetwork: edgeNetwork(target.Name),
	})
}

// reset removes the stack of a preview including its data.
func (s *Service) reset(ctx context.Context, p *Preview) error {
	if err := s.engine.Remove(ctx, Project(p.Name), edgeNetwork(p.Name)); err != nil {
		return err
	}
	p.WebPort, p.ImageID, p.ImageRevision, p.DeployedCommit, p.DeployedAt = 0, "", "", "", nil
	s.record(p, StatusDeploying, "")
	if err := s.repo.SetResetRequested(ctx, p.Name, false); err != nil {
		return fmt.Errorf("clear reset request: %w", err)
	}
	p.ResetRequested = false
	return nil
}

// imageRevision reads which commit the application image was built from. The
// label is optional, so a failure only keeps what was known.
func (s *Service) imageRevision(ctx context.Context, p *Preview, image string) string {
	revision, err := s.engine.ImageRevision(ctx, image)
	if err != nil {
		s.logger.Warn("read image revision", "preview", p.Name, "error", err)
		return p.ImageRevision
	}
	if !commitPattern.MatchString(revision) {
		return ""
	}
	return revision
}

// record sets and saves the status of a preview. Results caused by a shutdown
// are discarded, so that an interrupted deployment does not look like a failure.
func (s *Service) record(p *Preview, status Status, message string) {
	if s.ctx.Err() != nil {
		return
	}
	message = truncate(message)
	if status == StatusFailed && (p.Status != StatusFailed || p.Message != message) {
		s.logger.Warn("preview failed", "preview", p.Name, "reason", message)
	}
	p.Status, p.Message = status, message
	if err := s.repo.Save(s.ctx, *p); err != nil {
		s.logger.Error("save preview", "preview", p.Name, "error", err)
	}
}

func truncate(message string) string {
	if len(message) <= maxMessageLength {
		return message
	}
	cut := maxMessageLength
	for !utf8.RuneStart(message[cut]) {
		cut--
	}
	return message[:cut] + "…"
}
