package preview

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"unicode/utf8"

	"github.com/Neokil/branchverse/internal/stack"
)

const maxMessageLength = 1000

// commitPattern matches full and shortened commit IDs.
var commitPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

// The functions in this file change previews. They only run in the queue, which
// lets one of them at a time work on a preview.

// apply brings one preview in line with its target and with what a user asked
// for.
func (s *Service) apply(target Target) {
	if s.ctx.Err() != nil {
		return
	}
	p, err := s.repo.Get(s.ctx, target.Name)
	if errors.Is(err, ErrNotFound) {
		// A deletion finished while this task was waiting.
		p = s.newPreview(target)
		err = s.repo.Add(s.ctx, p)
	}
	if err != nil {
		s.logger.Error("read preview", "preview", target.Name, "error", err)
		return
	}
	changed := p.Commit != target.Commit
	p.Target = target
	ctx, cancel := context.WithTimeout(s.ctx, s.config.DeployTimeout)
	defer cancel()

	switch p.Requested {
	case ActionDelete:
		s.remove(ctx, &p)
	case ActionStop:
		s.stop(ctx, &p)
	default:
		if changed || p.Status == StatusRemoving || p.Status == StatusStopped {
			p.Status, p.Message = StatusPending, ""
		}
		if err := s.repo.Save(s.ctx, p); err != nil {
			s.logger.Error("save preview", "preview", p.Name, "error", err)
			return
		}
		status, message := s.deploy(ctx, &p)
		s.record(&p, status, message)
	}
}

// resume applies a request to a preview without waiting for a sync, using the
// target it already has.
func (s *Service) resume(name string) {
	p, ok := s.find(name)
	// Only a sync knows whether a preview that is going away is wanted again.
	if ok && (p.Status != StatusRemoving || p.Requested == ActionDelete) {
		s.apply(p.Target)
	}
}

// retire removes a preview that is no longer wanted.
func (s *Service) retire(name string) {
	if p, ok := s.find(name); ok {
		ctx, cancel := context.WithTimeout(s.ctx, s.config.DeployTimeout)
		defer cancel()
		s.remove(ctx, &p)
	}
}

// find reads a preview for a task, which has nothing to do without one.
func (s *Service) find(name string) (Preview, bool) {
	if s.ctx.Err() != nil {
		return Preview{}, false
	}
	p, err := s.repo.Get(s.ctx, name)
	if err != nil && !errors.Is(err, ErrNotFound) {
		s.logger.Error("read preview", "preview", name, "error", err)
	}
	return p, err == nil
}

// remove deletes the containers, data and record of a preview.
func (s *Service) remove(ctx context.Context, p *Preview) {
	s.record(p, StatusRemoving, "")
	if err := s.engine.Remove(ctx, Project(p.Name), edgeNetwork(p.Name)); err != nil {
		s.record(p, StatusRemoving, "Removal failed and will be retried: "+err.Error())
		return
	}
	if err := s.repo.Delete(s.ctx, p.Name); err != nil {
		s.logger.Error("delete preview", "preview", p.Name, "error", err)
		return
	}
	s.logger.Info("preview removed", "preview", p.Name)
}

// stop stops the containers of a preview. Every sync repeats it, so containers
// that came back, for example after a restart of Docker, are stopped again.
func (s *Service) stop(ctx context.Context, p *Preview) {
	if err := s.engine.Stop(ctx, Project(p.Name)); err != nil {
		s.record(p, StatusFailed, "Stopping failed and will be retried: "+err.Error())
		return
	}
	s.record(p, StatusStopped, "")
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

	if p.Requested == ActionRestart || p.Status == StatusPending {
		s.record(p, StatusDeploying, "")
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
	if err := s.up(ctx, p); err != nil {
		return StatusFailed, "Starting failed: " + err.Error()
	}
	if err := s.engine.Attach(ctx, edgeNetwork(p.Name)); err != nil {
		return StatusFailed, "Connecting to the preview failed: " + err.Error()
	}

	imageID, err := s.engine.ImageIDs(ctx, project)
	if err != nil {
		s.logger.Warn("read image ids", "preview", p.Name, "error", s.redactor.Replace(err.Error()))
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

// up starts the containers of a preview and replaces all of them if a restart
// was requested.
func (s *Service) up(ctx context.Context, p *Preview) error {
	restart := p.Requested == ActionRestart
	err := s.engine.Up(ctx, Project(p.Name), restart)
	// One attempt completes a restart: later syncs must not replace the
	// containers again and again. An interrupted attempt does not count.
	if restart && s.ctx.Err() == nil {
		if err := s.repo.CompleteRestart(s.ctx, p.Name); err != nil {
			s.logger.Error("complete restart", "preview", p.Name, "error", err)
		}
	}
	return err
}

// render turns the Compose file of the repository into the model to execute.
func (s *Service) render(raw []byte, target Target, image string) (stack.Stack, error) {
	variables := map[string]string{}
	maps.Copy(variables, s.config.SharedVariables)
	// Set afterwards, so that nothing replaces the values of the preview.
	maps.Copy(variables, map[string]string{
		stack.TagVariable:      target.Tag,
		stack.AppImageVariable: image,
		"BRANCHVERSE_NAME":     target.Name,
		"BRANCHVERSE_HOST":     s.config.Hosts.Host(target.Name),
		"BRANCHVERSE_URL":      s.URL(target.Name),
	})
	return stack.Render(raw, stack.Options{
		Variables:   variables,
		Alias:       Project(target.Name),
		EdgeNetwork: edgeNetwork(target.Name),
	})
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
	// Hidden first, because shortening could leave a part of a value.
	message = truncate(s.redactor.Replace(message))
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
