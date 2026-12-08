package com.acme.shop.customer;

import com.acme.shop.common.BaseEntity;
import jakarta.persistence.Column;
import jakarta.persistence.Entity;

@Entity
public class Customer extends BaseEntity {

    @Column(unique = true)
    private String email;

    public String getEmail() {
        return email;
    }
}
