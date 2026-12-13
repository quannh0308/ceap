import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Button } from '../ui/Button';
import { BANK_TOUR, readTourStep, saveTourStep, TOUR_ENDED } from './tour';

function TourOffer({ onStart, onEnd }: { onStart: () => void; onEnd: () => void }) {
  return (
    <>
      <h2 className="tour-title">Retail bank tour</h2>
      <p>See CEAP hold risky payments on bank-like data, in 5 short steps.</p>
      <div className="tour-actions">
        <Button variant="text" onClick={onEnd}>No thanks</Button>
        <Button onClick={onStart}>Start the tour</Button>
      </div>
    </>
  );
}

function TourStepCard({ step, onGo, onEnd }: { step: number; onGo: (n: number) => void; onEnd: () => void }) {
  const current = BANK_TOUR[step];
  const last = step + 1 === BANK_TOUR.length;
  return (
    <>
      <p className="tour-count">Step {step + 1} of {BANK_TOUR.length}</p>
      <h2 className="tour-title">{current.title}</h2>
      <p>{current.text}</p>
      <div className="tour-actions">
        <Button variant="text" onClick={onEnd}>End tour</Button>
        {step > 0 && <Button variant="outlined" onClick={() => onGo(step - 1)}>Back</Button>}
        <Button onClick={() => (last ? onEnd() : onGo(step + 1))}>{last ? 'Finish' : 'Next'}</Button>
      </div>
    </>
  );
}

export function BankTour() {
  const navigate = useNavigate();
  const [step, setStep] = useState<number | null>(() => readTourStep());
  const go = (next: number) => {
    saveTourStep(next);
    setStep(next);
    if (next >= 0 && next < BANK_TOUR.length) navigate(BANK_TOUR[next].path);
  };
  const end = () => go(TOUR_ENDED);
  if (step === TOUR_ENDED || (step !== null && step >= BANK_TOUR.length)) return null;
  return (
    <section className="tour" aria-label="Retail bank tour">
      {step === null ? <TourOffer onStart={() => go(0)} onEnd={end} /> : <TourStepCard step={step} onGo={go} onEnd={end} />}
    </section>
  );
}
