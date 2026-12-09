package backend

type ActivationService struct{}

func NewActivationService(_ *Store, _ *SecretBox) *ActivationService {
	return &ActivationService{}
}

func (a *ActivationService) Status() bool {
	return true
}

func (a *ActivationService) Activate(_ string) error {
	return nil
}
