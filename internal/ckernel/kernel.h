#ifndef BUDDY_KERNEL_H
#define BUDDY_KERNEL_H

#ifdef __cplusplus
extern "C" {
#endif

/* Pure, allocation-free scalar math kernel for Buddy's drives/attention.
 * Mirrors the Go formulas exactly; clamp01-based formulas map NaN to 0. */

double buddy_clamp01(double v);
void buddy_step_awake(double energy, double curiosity, double dt,
                      double energy_rate, double curiosity_rate, double scale,
                      double *out_energy, double *out_curiosity);
double buddy_restore_asleep(double energy, double dt, double restore_per_sec, double scale);
double buddy_decay_curiosity(double curiosity, double dt, double per_min);
double buddy_satisfy_curiosity(double curiosity, double amount);
double buddy_salience(double w_mismatch, double mismatch, double w_novelty, double novelty);
double buddy_mismatch(double energy, double energy_setpoint,
                      double curiosity, double curiosity_setpoint);
double buddy_seenness(double age_seconds, double half_life);
double buddy_novelty(double seenness);

#ifdef __cplusplus
}
#endif

#endif
