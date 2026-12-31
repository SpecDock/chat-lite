import { useRef } from 'react';
import { useGSAP } from '@gsap/react';
import { gsap } from 'gsap';
import './auth.css';

gsap.registerPlugin(useGSAP);

export function useAuthCardMotion(view: 'login' | 'register' | 'request' | 'complete') {
  const cardRef = useRef<HTMLElement>(null);

  useGSAP(() => {
    const card = cardRef.current;
    if (!card) return;
    const media = gsap.matchMedia();
    media.add('(prefers-reduced-motion: no-preference)', () => {
      gsap.fromTo(card, { opacity: 0.84, y: 6 }, {
        opacity: 1,
        y: 0,
        duration: 0.22,
        ease: 'power2.out',
        clearProps: 'opacity,transform',
      });
    });
    return () => media.revert();
  }, { scope: cardRef, dependencies: [view], revertOnUpdate: true });

  return cardRef;
}
