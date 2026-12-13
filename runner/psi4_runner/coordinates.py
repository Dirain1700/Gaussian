"""Move the previous structure onto a frozen internal-coordinate target."""

import math

import numpy as np


def unit(v):
    norm = np.linalg.norm(v)
    if norm < 1e-10 or not math.isfinite(norm):
        raise ValueError("undefined scan coordinate")
    return v / norm


def rotate(v, axis, radians):
    return (v * math.cos(radians) + np.cross(axis, v) * math.sin(radians)
            + axis * np.dot(axis, v) * (1 - math.cos(radians)))


def seed(atoms, point):
    xyz = np.array([coords for _, coords in atoms], dtype=float)
    ids = [i - 1 for i in point.atoms]
    a, b = xyz[ids[:2]]
    if point.kind == "B":
        # Distribute a stretch symmetrically (the frozen Opt relaxes all remaining degrees).
        direction = unit(a - b)
        displacement = (point.target - np.linalg.norm(a - b)) / 2 * direction
        xyz[ids[0]] += displacement
        xyz[ids[1]] -= displacement
    elif point.kind == "A":
        c = xyz[ids[2]]
        u, v = unit(a - b), unit(c - b)
        normal = np.cross(u, v)
        angle = math.atan2(np.linalg.norm(normal), np.dot(u, v))
        xyz[ids[2]] = b + rotate(c - b, unit(normal), math.radians(point.target) - angle)
    else:
        c, d = xyz[ids[2:]]
        axis = unit(c - b)
        u, v = unit(np.cross(a - b, axis)), unit(np.cross(d - c, axis))
        angle = math.atan2(np.dot(np.cross(axis, u), v), np.dot(u, v))
        delta = math.remainder(math.radians(point.target) - angle, 2 * math.pi)
        xyz[ids[3]] = c + rotate(d - c, axis, delta)
    return [(el, coord) for (el, _), coord in zip(atoms, xyz)]
