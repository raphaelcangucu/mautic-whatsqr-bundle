package session

import "context"

// Optional extension preserves all existing text-only clients and mocks.
type audioClient interface {
	SendAudio(context.Context, string, []byte, string, string) (string, error)
}

func (m *Manager) SendAudio(ctx context.Context, id, to string, data []byte, mime, requestID string) (string, error) {
	client, err := m.connectedClient(id)
	if err != nil {
		return "", err
	}
	audio, ok := client.(audioClient)
	if !ok {
		return "", ErrNotConnected
	}
	return audio.SendAudio(ctx, to, data, mime, requestID)
}

type imageClient interface {
	SendImage(context.Context, string, []byte, string, string, string) (string, error)
}

func (m *Manager) SendImage(ctx context.Context, id, to string, data []byte, mime, caption, requestID string) (string, error) {
	client, err := m.connectedClient(id)
	if err != nil {
		return "", err
	}
	image, ok := client.(imageClient)
	if !ok {
		return "", ErrNotConnected
	}
	return image.SendImage(ctx, to, data, mime, caption, requestID)
}

func (m *Manager) connectedClient(id string) (Client, error) {
	lv, err := m.find(id)
	if err != nil {
		return nil, err
	}
	var client Client
	if err = lv.ask(func() {
		if lv.state.State() == Connected {
			client = lv.client
		}
	}); err != nil {
		return nil, err
	}
	if client == nil {
		return nil, ErrNotConnected
	}
	return client, nil
}
