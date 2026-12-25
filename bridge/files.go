package main

import (
	"io/fs"
	"path"
	"time"
)

// signal-cli stores more than the watch needs, such as previews of links and of quoted pictures, and deletes none of it.

const (
	sweepEvery = time.Minute
	// A file comes before the message it belongs to, so new ones get some time
	sweepGrace = 15 * time.Minute
	maxFiles   = 1 << 30 // bytes of pictures; beyond that the oldest go first
)

func (b *Bridge) keepTidy() {
	for {
		b.sweep(sweepGrace, maxFiles)
		select {
		case <-b.ctx.Done():
			return
		case <-time.After(sweepEvery):
		}
	}
}

// sweep deletes files of signal-cli that no stored message needs, once they are older than grace.
func (b *Bridge) sweep(grace time.Duration, limit int64) {
	b.mu.Lock()
	defer b.mu.Unlock() // nobody joins or leaves meanwhile
	needed := map[string]bool{}
	var latest []string
	for _, a := range b.accounts {
		files, err := a.chats.files()
		if err != nil {
			if b.ctx.Err() == nil {
				b.log.Err(err).Msg("Cannot tell which files are needed")
			}
			return
		}
		for _, f := range files {
			if !needed[f] {
				needed[f] = true
				latest = append(latest, f)
			}
		}
	}
	root, err := b.signalFiles()
	if err != nil {
		return
	}
	defer root.Close()
	sizes := map[string]int64{}
	var waiting int64 // bytes that no message has asked for yet
	early := []string{}
	folders := []string{"attachments", "avatars"}
	if len(b.accounts) == 0 {
		folders = append(folders, "stickers")
	}
	for _, folder := range folders {
		_ = fs.WalkDir(root.FS(), folder, func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if needed[name] {
				sizes[name] = info.Size()
			} else if time.Since(info.ModTime()) >= grace {
				if err = root.Remove(name); err != nil {
					b.log.Warn().Err(err).Msg("Cannot delete a file nobody needs")
				}
			} else {
				waiting += info.Size()
				if time.Since(info.ModTime()) > time.Minute {
					early = append(early, name)
				}
			}
			return nil
		})
	}
	if waiting > limit/2 { // somebody is flooding: no time for these
		for _, name := range early {
			_ = root.Remove(name)
		}
	}
	var total int64
	for _, name := range latest {
		if total += sizes[name]; total > limit && sizes[name] > 0 {
			_ = root.Remove(name)
		}
	}
}

func (b *Bridge) fileSize(name string) int64 {
	root, err := b.signalFiles()
	if err != nil {
		return 0
	}
	defer root.Close()
	info, err := root.Stat(path.Clean(name))
	if err != nil {
		return 0
	}
	return info.Size()
}
