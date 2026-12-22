#include <math.h>

#include "kernel.h"

static double clamp01(double v) {
    if (isnan(v)) {
        return 0.0;
    }
    if (v < 0.0) {
        return 0.0;
    }
    if (v > 1.0) {
        return 1.0;
    }
    return v;
}

double buddy_clamp01(double v) {
    return clamp01(v);
}

void buddy_step_awake(double energy, double curiosity, double dt,
                      double energy_rate, double curiosity_rate, double scale,
                      double *out_energy, double *out_curiosity) {
    *out_energy = clamp01(energy + energy_rate * dt * scale);
    *out_curiosity = clamp01(curiosity + curiosity_rate * dt * scale);
}

double buddy_restore_asleep(double energy, double dt, double restore_per_sec, double scale) {
    return clamp01(energy - restore_per_sec * dt * scale);
}

double buddy_decay_curiosity(double curiosity, double dt, double per_min) {
    return clamp01(curiosity - per_min * (dt / 60.0));
}

double buddy_satisfy_curiosity(double curiosity, double amount) {
    return clamp01(curiosity - amount);
}

double buddy_salience(double w_mismatch, double mismatch, double w_novelty, double novelty) {
    return clamp01(w_mismatch * mismatch + w_novelty * novelty);
}

double buddy_mismatch(double energy, double energy_setpoint,
                      double curiosity, double curiosity_setpoint) {
    double m = (fabs(energy - energy_setpoint) + fabs(curiosity - curiosity_setpoint)) / 2.0;
    return clamp01(m);
}

double buddy_seenness(double age_seconds, double half_life) {
    if (isnan(age_seconds) || age_seconds <= 0.0) {
        return 1.0;
    }
    if (isnan(half_life) || half_life <= 0.0) {
        return 0.0; /* invalid half-life: treat as fully unseen, never +Inf/NaN */
    }
    double v = exp(-age_seconds / half_life);
    return isnan(v) ? 0.0 : v;
}

double buddy_novelty(double seenness) {
    return clamp01(1.0 - seenness);
}
